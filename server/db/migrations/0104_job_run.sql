CREATE TABLE "job_run" (
	"name" text PRIMARY KEY NOT NULL,
	"started_at" timestamp with time zone NOT NULL
);
--> statement-breakpoint
-- One row per background sweep, seeded far in the past so the first activity runs each of them. Not a
-- tenant table: no RLS. The default privileges of 0002 give the app role every DML right on a new table;
-- it only reads and updates this one (the claim), so insert and delete are taken away.
INSERT INTO "job_run" ("name", "started_at") VALUES
	('text:sweep', 'epoch'),
	('purge:sweep', 'epoch'),
	('ledger:sweep', 'epoch'),
	('auth:sweep', 'epoch');
--> statement-breakpoint
REVOKE INSERT, DELETE ON "job_run" FROM ctxflow_app;
