CREATE TABLE IF NOT EXISTS cart_items (
    owner_id text NOT NULL CHECK (btrim(owner_id) <> ''),
    product_id bigint NOT NULL CHECK (product_id > 0),
    name text NOT NULL CHECK (btrim(name) <> ''),
    price bigint NOT NULL CHECK (price > 0),
    quantity integer NOT NULL CHECK (quantity > 0),
    PRIMARY KEY (owner_id, product_id)
);
