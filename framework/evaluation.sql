CREATE OR REPLACE VIEW kern.evaluation_evl AS
 SELECT app_key,def_name evl_action,def_value->'Scenarios' evl_scenarios,def_value->>'Scope' evl_scope,(def_value->>'MinSamples')::int evl_min_samples
 FROM kern.active_definitions WHERE def_kind='Evaluations';
CREATE OR REPLACE VIEW kern.criterion_crt AS
 SELECT app_key,def_owner crt_action,def_name crt_name,def_value->>'Kind' crt_kind,def_value crt_rule
 FROM kern.active_definitions WHERE def_kind='Criteria';

CREATE OR REPLACE VIEW kern.translation_trn AS
 SELECT app_key,def_owner trn_language,def_name trn_key,def_value->>'Label' trn_label,
 def_value->>'Description' trn_description,def_value->'Terms' trn_terms,def_value->>'Answer' trn_answer
 FROM kern.active_definitions WHERE def_kind='Translations';
CREATE OR REPLACE VIEW kern.exchange_rate_xrt AS
 SELECT app_key,def_name xrt_name,def_value->>'From' xrt_from,def_value->>'To' xrt_to,
 (def_value->>'Date')::date xrt_date,(def_value->>'Factor')::numeric xrt_factor,def_value->>'Source' xrt_source
 FROM kern.active_definitions WHERE def_kind='ExchangeRates';
CREATE OR REPLACE VIEW kern.calendar_cal AS
 SELECT app_key,def_name cal_name,def_value->>'Zone' cal_zone,def_value->'Days' cal_days,
 def_value->'Holidays' cal_holidays,(def_value->>'Open')::integer cal_start,(def_value->>'Close')::integer cal_end
 FROM kern.active_definitions WHERE def_kind='Calendars';
