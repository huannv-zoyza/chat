-- Tự động phía máy chủ: cài đặt của người chơi, máy chủ chạy một lượt mỗi phút kể cả khi họ offline.
CREATE TABLE IF NOT EXISTS farm_auto (
    user_id        INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    on_            INTEGER NOT NULL DEFAULT 0,
    crop           TEXT    NOT NULL DEFAULT '',
    kitchen_recipe TEXT    NOT NULL DEFAULT '',
    juicer_recipe  TEXT    NOT NULL DEFAULT '',
    buy_feed       INTEGER NOT NULL DEFAULT 0,
    deliver        INTEGER NOT NULL DEFAULT 0,
    sell           INTEGER NOT NULL DEFAULT 0,
    keep           INTEGER NOT NULL DEFAULT 0,
    last_run       INTEGER NOT NULL DEFAULT 0
);
