-- Custom SQL migration file, put your code below! --
--> statement-breakpoint
-- The head cannot be set freely by the app role: it must start at 0 and may only move to the
-- seq and hash of the last event of its chain (appends insert events first, then bump the head).
CREATE FUNCTION evidence_chain_head_guard() RETURNS trigger
LANGUAGE plpgsql
SET search_path = ''
AS $$
DECLARE
  last_seq bigint;
  last_hash text;
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.seq <> 0 OR NEW.hash IS NOT NULL THEN
      RAISE EXCEPTION 'evidence_chain_head: a new head must start at seq 0 with no hash';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.tenant_id, NEW.project_id, NEW.environment_id) IS DISTINCT FROM (OLD.tenant_id, OLD.project_id, OLD.environment_id) THEN
    RAISE EXCEPTION 'evidence_chain_head: the chain key cannot change';
  END IF;
  SELECT e.seq, e.hash INTO last_seq, last_hash
  FROM public.evidence_event e
  WHERE e.tenant_id = NEW.tenant_id AND e.project_id = NEW.project_id AND e.environment_id = NEW.environment_id
  ORDER BY e.seq DESC LIMIT 1;
  IF NEW.seq <= OLD.seq OR NEW.seq IS DISTINCT FROM last_seq OR NEW.hash IS DISTINCT FROM last_hash THEN
    RAISE EXCEPTION 'evidence_chain_head: head must move forward to the last event of the chain';
  END IF;
  RETURN NEW;
END
$$;
--> statement-breakpoint
CREATE TRIGGER "evidence_chain_head_guard" BEFORE INSERT OR UPDATE ON "evidence_chain_head"
  FOR EACH ROW EXECUTE FUNCTION evidence_chain_head_guard();
