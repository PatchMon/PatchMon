-- Settings documents must stay valid for policy.ParseForWrite, and mean the same time and zone as before.
CREATE FUNCTION pg_temp.short_time(t TEXT) RETURNS TEXT LANGUAGE sql IMMUTABLE AS $$
    SELECT COALESCE(lpad(m[1], 2, '0') || ':' || lpad(m[2], 2, '0') || COALESCE(':' || lpad(m[3], 2, '0'), ''), left(btrim(t), 8))
    FROM (SELECT regexp_match(t, '^\D*0*(\d{1,2}):\D?0*(\d{1,2})(?::\D?0*(\d{1,2}))?\D*$') AS m) x
$$;

CREATE FUNCTION pg_temp.short_schedule(s JSONB) RETURNS JSONB LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN length(zone) > 64 THEN d - 'timezone' WHEN zone IS NOT NULL THEN d || jsonb_build_object('timezone', zone) ELSE d END
    FROM (SELECT s || CASE WHEN length(s ->> 'window_start') > 8 THEN jsonb_build_object('window_start', pg_temp.short_time(s ->> 'window_start')) ELSE '{}' END
                   || CASE WHEN length(s ->> 'fixed_time_utc') > 8 THEN jsonb_build_object('fixed_time_utc', pg_temp.short_time(s ->> 'fixed_time_utc')) ELSE '{}' END AS d,
                 CASE WHEN length(s ->> 'timezone') > 64 THEN regexp_replace(s ->> 'timezone', '(^|/)(\.?/)+', '\1', 'g') ELSE s ->> 'timezone' END AS zone) x
$$;

UPDATE policies SET settings = jsonb_set(settings, '{schedule}', pg_temp.short_schedule(settings -> 'schedule'))
WHERE length(settings -> 'schedule' ->> 'window_start') > 8 OR length(settings -> 'schedule' ->> 'fixed_time_utc') > 8 OR length(settings -> 'schedule' ->> 'timezone') > 64;

UPDATE host_policy_overrides SET settings = jsonb_set(settings, '{schedule}', pg_temp.short_schedule(settings -> 'schedule'))
WHERE length(settings -> 'schedule' ->> 'window_start') > 8 OR length(settings -> 'schedule' ->> 'fixed_time_utc') > 8 OR length(settings -> 'schedule' ->> 'timezone') > 64;
