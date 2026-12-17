CREATE TABLE IF NOT EXISTS blobs (
    hash            VARCHAR(52) NOT NULL PRIMARY KEY,
    size            BIGINT NOT NULL,
    storage_backend VARCHAR(16) NOT NULL,
    state           VARCHAR(16) NOT NULL,
    updated_at      BIGINT NOT NULL,
    purged_at       BIGINT,
    KEY ix_blobs_state_updated (state, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS uploads (
    id                BIGINT NOT NULL PRIMARY KEY AUTO_INCREMENT,
    share_id          VARCHAR(32) NOT NULL,
    blob_hash         VARCHAR(52) NOT NULL,
    original_filename VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    size              BIGINT NOT NULL,
    storage_backend   VARCHAR(16) NOT NULL,
    download_mode     VARCHAR(8) NOT NULL,
    client_ip         VARCHAR(45) NOT NULL,
    user_agent        VARCHAR(512) NOT NULL DEFAULT '',
    upload_method     VARCHAR(8) NOT NULL,
    uploaded_at       BIGINT NOT NULL,
    expires_at        BIGINT NOT NULL,
    last_download_at  BIGINT NULL,
    presign_expires_at BIGINT NULL,
    download_count    BIGINT NOT NULL DEFAULT 0,
    deleted_at        BIGINT NULL,
    delete_reason     VARCHAR(16) NULL,
    delete_client_ip  VARCHAR(45) NULL,
    CONSTRAINT fk_uploads_blob_hash FOREIGN KEY (blob_hash) REFERENCES blobs(hash),
    UNIQUE KEY ux_uploads_share_id (share_id),
    KEY ix_uploads_expires (deleted_at, expires_at),
    KEY ix_uploads_blob_active (blob_hash, deleted_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
