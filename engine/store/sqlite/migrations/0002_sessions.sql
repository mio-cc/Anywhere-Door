-- 会话表（E.07.06；E.07.02 §4.1）：全文在 doc，pinned、updated_at、deleted_at、title 是排序和筛选用的冗余列。
-- 只用 SQLite 与 Postgres 都支持的写法。

-- +goose Up
CREATE TABLE hx_sessions (
    id TEXT NOT NULL PRIMARY KEY,
    pinned INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL,
    deleted_at TEXT,
    title TEXT NOT NULL,
    doc TEXT NOT NULL
);
CREATE INDEX hx_sessions_list ON hx_sessions (pinned DESC, updated_at DESC, id DESC);

-- +goose Down
DROP TABLE hx_sessions;
