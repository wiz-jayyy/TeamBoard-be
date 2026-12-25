-- +goose Up

CREATE TABLE users (
    id                BIGSERIAL PRIMARY KEY,
    email             TEXT        NOT NULL UNIQUE, -- always stored lowercase
    name              TEXT        NOT NULL,
    password_hash     TEXT,                        -- NULL for OAuth-only accounts
    avatar_url        TEXT        NOT NULL DEFAULT '',
    email_verified_at TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE oauth_accounts (
    id               BIGSERIAL PRIMARY KEY,
    user_id          BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider         TEXT        NOT NULL,
    provider_user_id TEXT        NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider, provider_user_id)
);

-- Refresh tokens are stored hashed: a database leak does not leak sessions.
CREATE TABLE refresh_tokens (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash TEXT        NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    user_agent TEXT        NOT NULL DEFAULT '',
    ip         TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX refresh_tokens_user_id_idx ON refresh_tokens (user_id);

-- One-time tokens for email verification and password reset.
CREATE TABLE user_tokens (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose    TEXT        NOT NULL CHECK (purpose IN ('verify_email', 'reset_password')),
    token_hash TEXT        NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE workspaces (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL,
    owner_id   BIGINT      NOT NULL REFERENCES users (id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ
);

CREATE TABLE workspace_members (
    workspace_id BIGINT      NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role         TEXT        NOT NULL CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id)
);
CREATE INDEX workspace_members_user_id_idx ON workspace_members (user_id);

CREATE TABLE invitations (
    id            BIGSERIAL PRIMARY KEY,
    workspace_id  BIGINT      NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    email         TEXT        NOT NULL,
    role          TEXT        NOT NULL CHECK (role IN ('admin', 'member', 'viewer')),
    token_hash    TEXT        NOT NULL UNIQUE,
    invited_by_id BIGINT      NOT NULL REFERENCES users (id),
    expires_at    TIMESTAMPTZ NOT NULL,
    accepted_at   TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX invitations_workspace_id_idx ON invitations (workspace_id);

CREATE TABLE boards (
    id           BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT      NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name         TEXT        NOT NULL,
    description  TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at   TIMESTAMPTZ
);
CREATE INDEX boards_workspace_id_idx ON boards (workspace_id) WHERE deleted_at IS NULL;

CREATE TABLE lists (
    id         BIGSERIAL PRIMARY KEY,
    board_id   BIGINT           NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    name       TEXT             NOT NULL,
    position   DOUBLE PRECISION NOT NULL,
    created_at TIMESTAMPTZ      NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ      NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ
);
CREATE INDEX lists_board_position_idx ON lists (board_id, position) WHERE deleted_at IS NULL;

CREATE TABLE cards (
    id               BIGSERIAL PRIMARY KEY,
    board_id         BIGINT           NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    list_id          BIGINT           NOT NULL REFERENCES lists (id) ON DELETE CASCADE,
    title            TEXT             NOT NULL,
    description      TEXT             NOT NULL DEFAULT '',
    position         DOUBLE PRECISION NOT NULL,
    due_date         TIMESTAMPTZ,
    assignee_id      BIGINT           REFERENCES users (id) ON DELETE SET NULL,
    created_by_id    BIGINT           NOT NULL REFERENCES users (id),
    version          INTEGER          NOT NULL DEFAULT 1, -- optimistic locking
    reminder_sent_at TIMESTAMPTZ,
    created_at       TIMESTAMPTZ      NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ      NOT NULL DEFAULT now(),
    deleted_at       TIMESTAMPTZ,
    -- Full-text search vector, kept up to date by Postgres itself.
    search           TSVECTOR GENERATED ALWAYS AS (
        to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(description, ''))
    ) STORED
);
CREATE INDEX cards_list_position_idx ON cards (list_id, position) WHERE deleted_at IS NULL;
CREATE INDEX cards_board_id_idx ON cards (board_id) WHERE deleted_at IS NULL;
CREATE INDEX cards_search_idx ON cards USING GIN (search);
-- Partial index: the reminder job only ever looks at these rows.
CREATE INDEX cards_due_reminder_idx ON cards (due_date)
    WHERE reminder_sent_at IS NULL AND assignee_id IS NOT NULL AND deleted_at IS NULL;

CREATE TABLE comments (
    id         BIGSERIAL PRIMARY KEY,
    card_id    BIGINT      NOT NULL REFERENCES cards (id) ON DELETE CASCADE,
    author_id  BIGINT      NOT NULL REFERENCES users (id),
    body       TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ
);
CREATE INDEX comments_card_id_idx ON comments (card_id, id) WHERE deleted_at IS NULL;

CREATE TABLE attachments (
    id           BIGSERIAL PRIMARY KEY,
    card_id      BIGINT      NOT NULL REFERENCES cards (id) ON DELETE CASCADE,
    uploader_id  BIGINT      NOT NULL REFERENCES users (id),
    file_name    TEXT        NOT NULL,
    content_type TEXT        NOT NULL,
    size_bytes   BIGINT      NOT NULL,
    object_key   TEXT        NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX attachments_card_id_idx ON attachments (card_id);

-- Activity feed / audit log.
CREATE TABLE activities (
    id           BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT      NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    board_id     BIGINT      REFERENCES boards (id) ON DELETE CASCADE,
    actor_id     BIGINT      NOT NULL REFERENCES users (id),
    action       TEXT        NOT NULL,
    entity_type  TEXT        NOT NULL,
    entity_id    BIGINT      NOT NULL,
    data         JSONB       NOT NULL DEFAULT '{}',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX activities_board_idx ON activities (board_id, id DESC);
CREATE INDEX activities_workspace_idx ON activities (workspace_id, id DESC);

-- +goose Down
DROP TABLE activities;
DROP TABLE attachments;
DROP TABLE comments;
DROP TABLE cards;
DROP TABLE lists;
DROP TABLE boards;
DROP TABLE invitations;
DROP TABLE workspace_members;
DROP TABLE workspaces;
DROP TABLE user_tokens;
DROP TABLE refresh_tokens;
DROP TABLE oauth_accounts;
DROP TABLE users;
