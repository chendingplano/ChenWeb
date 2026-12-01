-- +goose Up
-- openspec assistant-spending-limits: a price definition can be tied to a Chat assistant and a model, so
-- that the dollar cost of a turn can be worked out from its tokens. Price Management edits them.
ALTER TABLE public.price_defs ADD COLUMN IF NOT EXISTS assistant TEXT NOT NULL DEFAULT ''
    CHECK (assistant IN ('', 'claude-code', 'codex'));
ALTER TABLE public.price_defs ADD COLUMN IF NOT EXISTS model TEXT NOT NULL DEFAULT '';

-- One price for each assistant and model (model names compare without case).
CREATE UNIQUE INDEX IF NOT EXISTS price_defs_assistant_model_unique
    ON public.price_defs (assistant, lower(model)) WHERE assistant <> '';

-- Cache writes are priced separately by some assistants.
ALTER TABLE public.price_items DROP CONSTRAINT IF EXISTS price_items_cache_check;
ALTER TABLE public.price_items ADD CONSTRAINT price_items_cache_check CHECK (cache IN ('', 'hit', 'miss', 'write'));

-- +goose Down
DELETE FROM public.price_items WHERE cache = 'write';
ALTER TABLE public.price_items DROP CONSTRAINT IF EXISTS price_items_cache_check;
ALTER TABLE public.price_items ADD CONSTRAINT price_items_cache_check CHECK (cache IN ('', 'hit', 'miss'));
DROP INDEX IF EXISTS public.price_defs_assistant_model_unique;
ALTER TABLE public.price_defs DROP COLUMN IF EXISTS model;
ALTER TABLE public.price_defs DROP COLUMN IF EXISTS assistant;
