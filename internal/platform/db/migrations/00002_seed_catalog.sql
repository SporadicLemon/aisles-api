-- +goose Up
INSERT INTO category (id, name, default_rank) VALUES
    ('produce', 'Fruit & veg', 0),
    ('bakery', 'Bakery', 1),
    ('meat_fish', 'Meat & fish', 2),
    ('deli', 'Deli', 3),
    ('chilled_dairy', 'Milk, cheese & yoghurt', 4),
    ('ready_meals', 'Ready meals', 5),
    ('free_from', 'Free from', 6),
    ('cupboard', 'Food cupboard', 7),
    ('world_foods', 'World foods', 8),
    ('breakfast', 'Breakfast', 9),
    ('snacks', 'Snacks & sweets', 10),
    ('drinks', 'Soft drinks', 11),
    ('alcohol', 'Beer, wine & spirits', 12),
    ('frozen', 'Frozen', 13),
    ('household', 'Household', 14),
    ('health_beauty', 'Health & beauty', 15),
    ('baby', 'Baby', 16),
    ('pet', 'Pet', 17);

INSERT INTO chain (id, name) VALUES
    ('tesco', 'Tesco'),
    ('sainsburys', 'Sainsbury''s'),
    ('asda', 'Asda'),
    ('morrisons', 'Morrisons'),
    ('aldi', 'Aldi'),
    ('lidl', 'Lidl'),
    ('co_op', 'Co-op'),
    ('waitrose', 'Waitrose'),
    ('m_and_s', 'M&S'),
    ('iceland', 'Iceland');

INSERT INTO layout (scope, scope_id, ordering, confidence, sample_size, version) VALUES
    ('national', 'gb', ARRAY[
        'produce',
        'bakery',
        'meat_fish',
        'deli',
        'chilled_dairy',
        'ready_meals',
        'free_from',
        'cupboard',
        'world_foods',
        'breakfast',
        'snacks',
        'drinks',
        'alcohol',
        'frozen',
        'household',
        'health_beauty',
        'baby',
        'pet'
    ], NULL, 0, 1);

-- +goose Down
DELETE FROM layout WHERE scope = 'national' AND scope_id = 'gb';
DELETE FROM chain;
DELETE FROM category;
