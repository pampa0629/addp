BEGIN;
ALTER TABLE system.iam_security_policy ADD COLUMN login_rate_limit_per_minute integer NOT NULL DEFAULT 60 CHECK (login_rate_limit_per_minute BETWEEN 1 AND 10000);
COMMIT;
