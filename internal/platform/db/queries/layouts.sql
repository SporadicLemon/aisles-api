-- name: BestLayout :one
-- The most specific layout for a store: its own, then its chain and format, then its
-- chain, then the national default.
SELECT scope, scope_id, ordering, confidence, sample_size, version
FROM layout
WHERE (scope = 'store' AND scope_id = @store_id::text)
   OR (scope = 'chain_format' AND scope_id = @chain_format::text)
   OR (scope = 'chain' AND scope_id = @chain_id::text)
   OR (scope = 'national' AND scope_id = 'gb')
ORDER BY CASE scope
    WHEN 'store' THEN 1
    WHEN 'chain_format' THEN 2
    WHEN 'chain' THEN 3
    ELSE 4
END
LIMIT 1;
