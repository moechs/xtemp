// Package cleanup expires upload records, reclaims unreferenced blobs and
// removes stale temporary upload files.
package cleanup

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moechs/xtemp/internal/config"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/store"
)

const (
	defaultBatchSize  = 500
	defaultStaleAfter = 15 * time.Minute
)

type Stats struct {
	CreatingRecovered int64
	PurgingRecovered  int64
	Expired           int
	Purged            int
	DeleteErrors      int
	TempRemoved       int
	StagingRemoved    int
}

type Cleaner struct {
	repo       *repo.Repo
	store      store.Store
	cfg        *config.Config
	logger     *slog.Logger
	Now        func() time.Time
	BatchSize  int
	StaleAfter time.Duration
}

func New(r *repo.Repo, s store.Store, cfg *config.Config, logger *slog.Logger) *Cleaner {
	return &Cleaner{
		repo:       r,
		store:      s,
		cfg:        cfg,
		logger:     logger,
		Now:        time.Now,
		BatchSize:  defaultBatchSize,
		StaleAfter: defaultStaleAfter,
	}
}

// Run executes cleanup immediately and then on the configured interval until
// the context is cancelled. The interval is re-read each cycle.
func (c *Cleaner) Run(ctx context.Context) {
	c.runAndLog(ctx)
	for {
		interval := time.Duration(c.cfg.Runtime().CleanupIntervalSeconds()) * time.Second
		if interval <= 0 {
			interval = time.Hour
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			c.runAndLog(ctx)
		}
	}
}

func (c *Cleaner) runAndLog(ctx context.Context) {
	stats, err := c.RunOnce(ctx)
	if err != nil && !errors.Is(err, context.Canceled) {
		c.logger.Error("cleanup failed", "error", err)
		return
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	c.logger.Info("cleanup completed",
		"expired", stats.Expired,
		"purged", stats.Purged,
		"delete_errors", stats.DeleteErrors,
		"temp_removed", stats.TempRemoved,
		"staging_removed", stats.StagingRemoved,
		"stale_creating", stats.CreatingRecovered,
		"stale_purging", stats.PurgingRecovered,
	)
}

func (c *Cleaner) RunOnce(ctx context.Context) (Stats, error) {
	var stats Stats
	rt := c.cfg.Runtime().Snapshot()
	now := c.Now().Unix()
	staleCutoff := now - int64(c.StaleAfter.Seconds())
	if staleCutoff < 0 {
		staleCutoff = 0
	}
	creating, purging, err := c.repo.RecoverStaleBlobs(ctx, now, staleCutoff)
	if err != nil {
		return stats, err
	}
	stats.CreatingRecovered = creating
	stats.PurgingRecovered = purging

	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		n, err := c.repo.ExpireUploads(ctx, now, c.BatchSize)
		if err != nil {
			return stats, err
		}
		stats.Expired += n
		if n < c.BatchSize {
			break
		}
	}

	downloadedCutoff := now
	if c.cfg.StorageType != config.StorageLocal {
		grace := rt.PresignExpirySeconds
		if grace > 0 {
			downloadedCutoff = now - grace
		}
	}
	attempted := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		blobs, err := c.repo.ListOrphanBlobs(ctx, now, downloadedCutoff, c.BatchSize)
		if err != nil {
			return stats, err
		}
		if len(blobs) == 0 {
			break
		}
		progressed := false
		for _, b := range blobs {
			if attempted[b.Hash] {
				continue
			}
			attempted[b.Hash] = true
			progressed = true
			if err := ctx.Err(); err != nil {
				return stats, err
			}
			if config.StorageFamily(b.StorageBackend) != c.cfg.StorageFamily() {
				c.logger.Warn("skip orphan blob recorded for a different storage backend",
					"hash", b.Hash, "blob_backend", b.StorageBackend, "configured_backend", c.cfg.StorageType)
				continue
			}
			ok, err := c.repo.StartBlobPurging(ctx, b.Hash, now, downloadedCutoff)
			if err != nil {
				c.logger.Error("mark blob purging failed", "hash", b.Hash, "error", err)
				stats.DeleteErrors++
				continue
			}
			if !ok {
				continue
			}
			if err := c.store.Delete(ctx, b.Hash); err != nil {
				stats.DeleteErrors++
				c.logger.Error("delete blob failed", "hash", b.Hash, "error", err)
				if _, revertErr := c.repo.CASBlobState(ctx, b.Hash, repo.BlobPurging, repo.BlobActive, now); revertErr != nil {
					c.logger.Error("revert blob state failed", "hash", b.Hash, "error", revertErr)
				}
				continue
			}
			ok, err = c.repo.MarkBlobPurged(ctx, b.Hash, now)
			if err != nil || !ok {
				c.logger.Error("mark blob purged failed", "hash", b.Hash, "error", err)
				continue
			}
			stats.Purged++
		}
		if !progressed || len(blobs) < c.BatchSize {
			break
		}
	}

	removed := c.cleanupTempFiles(now, rt.RetentionSeconds)
	stats.TempRemoved = removed
	stagingRemoved, err := c.cleanupStaging(now, rt.RetentionSeconds)
	if err != nil {
		c.logger.Warn("clean staging temp files failed", "error", err)
	}
	stats.StagingRemoved = stagingRemoved
	return stats, nil
}

func (c *Cleaner) tempCutoff(now, retention int64) time.Time {
	// Never reclaim temp files based on a very short upload retention while an
	// upload could still be streaming; active uploads refresh mtime per chunk.
	if retention < 3600 {
		retention = 3600
	}
	return time.Unix(now-retention, 0)
}

func (c *Cleaner) cleanupStaging(now, retention int64) (int, error) {
	sc, ok := c.store.(interface {
		CleanupStaging(olderThan time.Time) (int, error)
	})
	if !ok {
		return 0, nil
	}
	return sc.CleanupStaging(c.tempCutoff(now, retention))
}

func (c *Cleaner) cleanupTempFiles(now, retention int64) int {
	tmpDir := c.cfg.TmpPath
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			c.logger.Warn("read temp directory failed", "dir", tmpDir, "error", err)
		}
		return 0
	}
	cutoff := c.tempCutoff(now, retention)
	removed := 0
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "upload-") && !strings.HasPrefix(entry.Name(), "blob-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(tmpDir, entry.Name())); err != nil {
			c.logger.Warn("remove stale temp file failed", "name", entry.Name(), "error", err)
			continue
		}
		removed++
	}
	return removed
}
