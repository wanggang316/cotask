-- cotask: a skill that ships with cotask follows each release until a person
-- changes it. customized marks a built-in skill that a person changed; the
-- server then keeps the text of the team. A built-in skill whose update time
-- differs from its creation time was changed before this column existed.

ALTER TABLE skills ADD COLUMN customized INTEGER NOT NULL DEFAULT 0;
UPDATE skills SET customized = 1 WHERE builtin = 1 AND updated_at <> created_at;
