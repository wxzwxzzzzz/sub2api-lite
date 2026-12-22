ALTER TABLE proxies
    ADD COLUMN max_ws_connections integer NOT NULL DEFAULT 0,
    ADD CONSTRAINT lite_proxy_ws_capacity_range CHECK (max_ws_connections BETWEEN 0 AND 1000);
