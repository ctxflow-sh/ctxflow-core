-- Last owner: an organization always keeps at least one owner. The application checks it first (clear
-- 409), but two co-owners demoting or removing each other at the same time both see "another
-- owner exists". This trigger enforces it in the database: it locks the organization row, so
-- concurrent changes of one organization run one after the other, then counts the owners.
-- Runs with the privileges of the caller (no SECURITY DEFINER); search_path is pinned.
CREATE FUNCTION ctxflow_member_keep_owner()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, public
AS $$
BEGIN
  -- Row locks taken by the statement itself are not enough: lock the organization first.
  PERFORM 1 FROM public.organization WHERE id = OLD.organization_id FOR UPDATE;
  -- The organization is gone (cascade delete of the whole organization): nothing to protect.
  IF NOT FOUND THEN
    RETURN NULL;
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM public.member m
    WHERE m.organization_id = OLD.organization_id
      AND 'owner' = ANY (string_to_array(m.role, ','))
  ) THEN
    RAISE EXCEPTION 'ctxflow_last_owner: an organization needs at least one owner'
      USING ERRCODE = '23514', CONSTRAINT = 'member_keep_owner';
  END IF;
  RETURN NULL;
END;
$$;
--> statement-breakpoint
CREATE TRIGGER member_keep_owner
AFTER UPDATE OF role OR DELETE ON "member"
FOR EACH ROW EXECUTE FUNCTION ctxflow_member_keep_owner();
