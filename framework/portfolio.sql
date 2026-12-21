CREATE SCHEMA IF NOT EXISTS bk_hub;
CREATE TABLE IF NOT EXISTS bk_hub.tenant_tnt(
 tenant text PRIMARY KEY,app text NOT NULL,observed timestamptz NOT NULL,
 mrr bigint NOT NULL CHECK(mrr>=0),report jsonb NOT NULL);
CREATE TABLE IF NOT EXISTS bk_hub.movement_mov(
 tenant text REFERENCES bk_hub.tenant_tnt,observed timestamptz NOT NULL,
 kind text NOT NULL,prior bigint NOT NULL,current_cents bigint NOT NULL,
 PRIMARY KEY(tenant,observed));
CREATE TABLE IF NOT EXISTS bk_hub.daily_day(
 tenant text REFERENCES bk_hub.tenant_tnt,day date,observed timestamptz NOT NULL,
 mrr bigint NOT NULL,failed integer NOT NULL,samples integer NOT NULL,misses integer NOT NULL,
 PRIMARY KEY(tenant,day));
