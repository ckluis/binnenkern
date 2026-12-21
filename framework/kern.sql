CREATE SCHEMA IF NOT EXISTS kern;
CREATE TABLE IF NOT EXISTS kern.application_app(
 app_key text PRIMARY KEY, app_active bigint, app_generation bigint NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS kern.version_ver(
 ver_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 ver_app_fk text NOT NULL REFERENCES kern.application_app,
 ver_parent_fk bigint REFERENCES kern.version_ver,
 ver_created timestamptz NOT NULL DEFAULT now(), ver_author text NOT NULL,
 ver_message text NOT NULL, ver_digest text NOT NULL, UNIQUE(ver_app_fk,ver_id)
);
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM pg_constraint WHERE conrelid='kern.application_app'::regclass AND conname='active_version') THEN
 ALTER TABLE kern.application_app ADD CONSTRAINT active_version FOREIGN KEY(app_key,app_active) REFERENCES kern.version_ver(ver_app_fk,ver_id);
 END IF;
END $$;
CREATE TABLE IF NOT EXISTS kern.entity_ent(
 ent_ver_fk bigint REFERENCES kern.version_ver,ent_route text,ent_table text NOT NULL,
 ent_alias text NOT NULL,ent_position integer NOT NULL, PRIMARY KEY(ent_ver_fk, ent_route),UNIQUE(ent_ver_fk,ent_table)
);
CREATE TABLE IF NOT EXISTS kern.field_fld(
 fld_ver_fk bigint, fld_entity text NOT NULL, fld_name text, fld_key text NOT NULL,
 fld_type text NOT NULL,fld_label text NOT NULL,fld_description text NOT NULL,
 fld_unit text NOT NULL, fld_private boolean NOT NULL,fld_optional boolean NOT NULL,
 fld_position integer NOT NULL,fld_rules jsonb NOT NULL,
 PRIMARY KEY(fld_ver_fk,fld_name),
 FOREIGN KEY(fld_ver_fk,fld_entity) REFERENCES kern.entity_ent
);
CREATE TABLE IF NOT EXISTS kern.relationship_rel(
 rel_ver_fk bigint,rel_field text,rel_target text NOT NULL,rel_role text NOT NULL,
 rel_inverse text NOT NULL,rel_many boolean NOT NULL,
 PRIMARY KEY(rel_ver_fk,rel_field),
 FOREIGN KEY(rel_ver_fk,rel_field) REFERENCES kern.field_fld,
 FOREIGN KEY(rel_ver_fk,rel_target) REFERENCES kern.entity_ent
);
CREATE TABLE IF NOT EXISTS kern.definition_def(
 def_ver_fk bigint REFERENCES kern.version_ver, def_kind text,def_owner text,def_name text,def_value jsonb NOT NULL,
 PRIMARY KEY(def_ver_fk,def_kind,def_owner,def_name)
);
CREATE TABLE IF NOT EXISTS kern.dependency_dep(
 dep_ver_fk bigint REFERENCES kern.version_ver,dep_source text,dep_target text,dep_reason text,
 PRIMARY KEY(dep_ver_fk,dep_source,dep_target,dep_reason)
);
CREATE INDEX IF NOT EXISTS dep_reverse ON kern.dependency_dep(dep_ver_fk,dep_target);
CREATE OR REPLACE VIEW kern.active_definitions AS
 SELECT app_key, d.* FROM kern.application_app JOIN kern.definition_def d ON def_ver_fk=app_active;
CREATE OR REPLACE VIEW kern.metric_met AS
 SELECT app_key,def_owner met_report,def_name met_name,def_value->>'Left' met_left,def_value->>'Right' met_right,
 def_value->>'Measure' met_measure,def_value->>'Op' met_op,def_value->>'Unit' met_unit,def_value->>'Description' met_description
 FROM kern.active_definitions WHERE def_kind='Metrics';
CREATE OR REPLACE VIEW kern.active_relationships AS
 SELECT app_key,fld_entity AS source_entity,rel_field,rel_role,rel_target,rel_inverse,rel_many,fld_optional
 FROM kern.application_app JOIN kern.relationship_rel ON app_active=rel_ver_fk
 JOIN kern.field_fld ON fld_ver_fk=rel_ver_fk AND fld_name=rel_field;
CREATE OR REPLACE VIEW kern.active_dependencies AS
 SELECT app_key,dep_source,dep_target,dep_reason FROM kern.application_app JOIN kern.dependency_dep ON app_active=dep_ver_fk;
CREATE OR REPLACE FUNCTION kern.impact(application text,source_node text)
 RETURNS TABLE(dependent text) LANGUAGE sql STABLE AS $$
 WITH RECURSIVE found(node) AS (
 SELECT source_node UNION
 SELECT dep_target FROM kern.active_dependencies JOIN found ON dep_source=node WHERE app_key=application
 ) SELECT node FROM found WHERE node<>source_node ORDER BY node
$$;

CREATE OR REPLACE VIEW kern.concept_cpt AS
 SELECT app_key,def_owner cpt_entity,def_name cpt_name,def_value cpt_rules
 FROM kern.active_definitions WHERE def_kind='Views';
CREATE OR REPLACE VIEW kern.collection_col AS
 SELECT app_key,def_owner col_report,def_name col_name,def_value->>'Resource' col_entity,
 def_value->>'Scope' col_concept,def_value->>'Sum' col_sum,def_value->>'Date' col_date, def_value->'Groups' col_dimensions
 FROM kern.active_definitions WHERE def_kind='Collections';
CREATE OR REPLACE VIEW kern.action_act AS
 SELECT app_key,def_name act_name,def_value->>'Resource' act_entity,def_value->>'Event' act_event,
 def_value->'Inputs' act_inputs,def_value->'Require' act_requires,def_value->'Set' act_effects
 FROM kern.active_definitions WHERE def_kind='Actions';
CREATE OR REPLACE VIEW kern.workflow_step_wst AS
 SELECT app_key,def_owner wst_workflow,def_name::integer wst_position,def_value->>'Action' wst_action,
 def_value->>'When' wst_condition,def_value->>'WaitFor' wst_signal,def_value wst_step
 FROM kern.active_definitions WHERE def_kind='Steps';
CREATE OR REPLACE VIEW kern.policy_pol AS
 SELECT app_key,def_name pol_role,def_value->'Shared' pol_shared,def_value->'Owner' pol_owner,
 def_value->'Actions' pol_actions,def_value->'Reports' pol_reports
 FROM kern.active_definitions WHERE def_kind='Policies';
