-- area_restrictions: one row per area restriction (ADR 0009); the aggregate is a JSONB snapshot, the other
-- columns exist for lookups. area_name is compared and ordered bytewise (COLLATE "C"), whatever the collation
-- of the database, so the open list comes back in the order the in-memory double and the use cases sort by. No retention policy: the record is the tombstone of a caller-minted
-- restriction_id and there are a handful per day; the facts on Kafka are the audit trail.
-- close_episode and episode_at are the current close episode (the close key carries the episode, and the close
-- deadline counts from episode_at); they are columns as well as snapshot keys so a row can be read without the JSON.
CREATE TABLE area_restrictions (
    restriction_id TEXT COLLATE "C" PRIMARY KEY,
    area_name      TEXT COLLATE "C" NOT NULL,
    status         TEXT        NOT NULL CHECK (status IN ('REQUESTED', 'CLEARED', 'LIFTING', 'LIFTED')),
    requested_at   TIMESTAMPTZ NOT NULL,
    close_episode  INTEGER     NOT NULL CHECK (close_episode >= 1),
    episode_at     TIMESTAMPTZ NOT NULL,
    lifted_at      TIMESTAMPTZ,
    snapshot       JSONB       NOT NULL,
    version        BIGINT      NOT NULL,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- One open restriction per automation area: the use case checks under the flow lock; this index is the guard
-- and serves both open reads (by area, and the list in area order).
CREATE UNIQUE INDEX idx_area_restrictions_open_area ON area_restrictions (area_name) WHERE status <> 'LIFTED';
