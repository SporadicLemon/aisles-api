-- Hand-written walking orders. The nightly learning job (Phase 2) uses them as the starting
-- point for learning, and puts a seed back into `layout` when learned data is withdrawn.
-- Aldi and Lidl orders are drafts from general knowledge of UK stores (2026-12-15),
-- confirmed by the product owner; real trips refine them.

-- +goose Up
CREATE TABLE layout_seed (
    scope     text   NOT NULL CHECK (scope IN ('chain_format', 'chain', 'national')),
    scope_id  text   NOT NULL,
    ordering  text[] NOT NULL,
    PRIMARY KEY (scope, scope_id)
);

INSERT INTO layout_seed (scope, scope_id, ordering)
SELECT 'national', 'gb', array_agg(id ORDER BY default_rank) FROM category;

INSERT INTO layout_seed (scope, scope_id, ordering) VALUES
    ('chain', 'aldi', ARRAY[
        'produce', 'bakery', 'meat_fish', 'chilled_dairy', 'deli', 'ready_meals',
        'free_from', 'cupboard', 'world_foods', 'breakfast', 'snacks', 'drinks',
        'household', 'health_beauty', 'baby', 'pet', 'frozen', 'alcohol'
    ]),
    ('chain', 'lidl', ARRAY[
        'bakery', 'produce', 'meat_fish', 'chilled_dairy', 'deli', 'ready_meals',
        'free_from', 'cupboard', 'world_foods', 'breakfast', 'snacks', 'drinks',
        'alcohol', 'household', 'health_beauty', 'baby', 'pet', 'frozen'
    ]);

-- Served at once; version 1, no confidence, no samples. A chain layout already in the
-- database (added by hand) is kept.
INSERT INTO layout (scope, scope_id, ordering)
SELECT scope, scope_id, ordering FROM layout_seed WHERE scope = 'chain'
ON CONFLICT (scope, scope_id) DO NOTHING;

-- +goose Down
-- Removes only chain rows that are still the untouched seed; hand-added or learned rows stay.
DELETE FROM layout l USING layout_seed s
WHERE l.scope = s.scope AND l.scope_id = s.scope_id AND s.scope = 'chain'
  AND l.ordering = s.ordering AND l.sample_size = 0 AND l.confidence IS NULL;
DROP TABLE layout_seed;
