-- Hosted mode, schema 7: the delivery channel serve started with, so `check` can tell "no channel
-- configured" from "delivery stuck" without reading the environment of the shell that runs it.
-- One row, replaced at every serve startup.
CREATE TABLE delivery_channel (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    channel TEXT NOT NULL CHECK (channel IN ('bark', 'none')),
    set_at  TEXT NOT NULL
);
