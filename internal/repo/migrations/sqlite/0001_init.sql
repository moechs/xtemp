CREATE TABLE blobs (
    hash            VARCHAR(52) NOT NULL PRIMARY KEY,
    size            BIGINT NOT NULL,
    storage_backend VARCHAR(16) NOT NULL,
    state           VARCHAR(16) NOT NULL,
    updated_at      BIGINT NOT NULL,
    purged_at       BIGINT
);

CREATE INDEX ix_blobs_state_updated ON blobs(state, updated_at);

CREATE TABLE uploads (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    share_id          VARCHAR(32) NOT NULL,
    blob_hash         VARCHAR(52) NOT NULL,
    original_filename VARCHAR(255) NOT NULL,
    size              BIGINT NOT NULL,
    storage_backend   VARCHAR(16) NOT NULL,
    download_mode     VARCHAR(8) NOT NULL,
    client_ip         VARCHAR(45) NOT NULL,
    user_agent        VARCHAR(512) NOT NULL DEFAULT '',
    upload_method     VARCHAR(8) NOT NULL,
    uploaded_at       BIGINT NOT NULL,
    expires_at        BIGINT NOT NULL,
    last_download_at  BIGINT,
    presign_expires_at BIGINT,
    download_count    BIGINT NOT NULL DEFAULT 0,
    deleted_at        BIGINT,
    delete_reason     VARCHAR(16),
    delete_client_ip  VARCHAR(45),
    FOREIGN KEY (blob_hash) REFERENCES blobs(hash)
);

CREATE UNIQUE INDEX ux_uploads_share_id ON uploads(share_id);
CREATE INDEX ix_uploads_expires ON uploads(deleted_at, expires_at);
CREATE INDEX ix_uploads_blob_active ON uploads(blob_hash, deleted_at);
