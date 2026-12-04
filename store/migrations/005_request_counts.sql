-- How many requests each function got, by hour, for Requests · 24 h.
CREATE TABLE request_counts (
    function_id INTEGER NOT NULL REFERENCES functions (id) ON DELETE CASCADE,
    hour        INTEGER NOT NULL,  -- the hour's start, in Unix seconds
    requests    INTEGER NOT NULL,
    PRIMARY KEY (function_id, hour)
);
