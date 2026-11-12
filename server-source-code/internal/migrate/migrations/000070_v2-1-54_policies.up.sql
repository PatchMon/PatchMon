CREATE TABLE IF NOT EXISTS policies (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT,
    priority INTEGER NOT NULL DEFAULT 100,
    is_default BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS policies_one_default ON policies ((true)) WHERE is_default;
CREATE INDEX IF NOT EXISTS policies_priority_created ON policies (priority, created_at, id);

CREATE TABLE IF NOT EXISTS policy_assignments (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL CHECK (target_type IN ('group', 'host')),
    target_id TEXT NOT NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (target_type, target_id, policy_id)
);

CREATE INDEX IF NOT EXISTS policy_assignments_policy ON policy_assignments (policy_id);

CREATE TABLE IF NOT EXISTS policy_schedule (
    policy_id TEXT PRIMARY KEY REFERENCES policies(id) ON DELETE CASCADE,
    trigger TEXT NOT NULL DEFAULT 'manual' CHECK (trigger IN ('manual', 'on_available', 'on_available_delay', 'recurring')),
    delay_minutes INTEGER CHECK (delay_minutes >= 0),
    recurrence TEXT CHECK (recurrence IN ('daily', 'weekly', 'monthly')),
    weekdays INTEGER[],
    monthday INTEGER CHECK (monthday BETWEEN 1 AND 31),
    window_start TEXT,
    window_minutes INTEGER CHECK (window_minutes > 0),
    timezone TEXT,
    scope TEXT NOT NULL DEFAULT 'all' CHECK (scope IN ('security', 'all')),
    approval TEXT NOT NULL DEFAULT 'auto' CHECK (approval IN ('auto', 'approve_first')),
    patch_delay_type TEXT NOT NULL DEFAULT 'immediate' CHECK (patch_delay_type IN ('immediate', 'delayed', 'fixed_time')),
    fixed_time_utc TEXT,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS policy_reboot (
    policy_id TEXT PRIMARY KEY REFERENCES policies(id) ON DELETE CASCADE,
    reboot_policy TEXT NOT NULL DEFAULT 'never' CHECK (reboot_policy IN ('never', 'if_required', 'always')),
    wait_minutes INTEGER NOT NULL DEFAULT 0 CHECK (wait_minutes >= 0),
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS policy_run_options (
    policy_id TEXT PRIMARY KEY REFERENCES policies(id) ON DELETE CASCADE,
    autoremove BOOLEAN NOT NULL DEFAULT false,
    purge BOOLEAN NOT NULL DEFAULT false,
    clean_cache BOOLEAN NOT NULL DEFAULT false,
    confold BOOLEAN NOT NULL DEFAULT false,
    apt_lock_wait_seconds INTEGER CHECK (apt_lock_wait_seconds BETWEEN 0 AND 3600),
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS policy_integrations (
    policy_id TEXT PRIMARY KEY REFERENCES policies(id) ON DELETE CASCADE,
    docker_enabled BOOLEAN,
    compliance_mode TEXT CHECK (compliance_mode IN ('off', 'on_demand', 'scheduled')),
    openscap_enabled BOOLEAN,
    docker_bench_enabled BOOLEAN,
    vuln_scanning_enabled BOOLEAN,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS host_policy_overrides (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    trigger TEXT CHECK (trigger IN ('manual', 'on_available', 'on_available_delay', 'recurring')),
    delay_minutes INTEGER CHECK (delay_minutes >= 0),
    recurrence TEXT CHECK (recurrence IN ('daily', 'weekly', 'monthly')),
    weekdays INTEGER[],
    monthday INTEGER CHECK (monthday BETWEEN 1 AND 31),
    window_start TEXT,
    window_minutes INTEGER CHECK (window_minutes > 0),
    timezone TEXT,
    scope TEXT CHECK (scope IN ('security', 'all')),
    approval TEXT CHECK (approval IN ('auto', 'approve_first')),
    patch_delay_type TEXT CHECK (patch_delay_type IN ('immediate', 'delayed', 'fixed_time')),
    fixed_time_utc TEXT,
    reboot_policy TEXT CHECK (reboot_policy IN ('never', 'if_required', 'always')),
    reboot_wait_minutes INTEGER CHECK (reboot_wait_minutes >= 0),
    autoremove BOOLEAN,
    purge BOOLEAN,
    clean_cache BOOLEAN,
    confold BOOLEAN,
    apt_lock_wait_seconds INTEGER CHECK (apt_lock_wait_seconds BETWEEN 0 AND 3600),
    docker_enabled BOOLEAN,
    compliance_mode TEXT CHECK (compliance_mode IN ('off', 'on_demand', 'scheduled')),
    openscap_enabled BOOLEAN,
    docker_bench_enabled BOOLEAN,
    vuln_scanning_enabled BOOLEAN,
    legacy_copy BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS coordination_rules (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('max_concurrent', 'mutually_exclusive', 'after')),
    limit_count INTEGER CHECK (limit_count >= 1),
    reboots_only BOOLEAN NOT NULL DEFAULT false,
    wait_minutes INTEGER CHECK (wait_minutes >= 0),
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS coordination_rule_targets (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    rule_id TEXT NOT NULL REFERENCES coordination_rules(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL CHECK (target_type IN ('group', 'host')),
    target_id TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'predecessor')),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (rule_id, target_type, target_id, role)
);

CREATE INDEX IF NOT EXISTS coordination_rule_targets_target ON coordination_rule_targets (target_type, target_id);

CREATE TABLE IF NOT EXISTS rollout_rings (
    id TEXT PRIMARY KEY,
    policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL CHECK (ordinal >= 1),
    soak_minutes INTEGER NOT NULL DEFAULT 0 CHECK (soak_minutes >= 0),
    wait_minutes INTEGER CHECK (wait_minutes >= 0),
    targets JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (policy_id, ordinal)
);

CREATE TABLE IF NOT EXISTS rollouts (
    id TEXT PRIMARY KEY,
    policy_id TEXT REFERENCES policies(id) ON DELETE SET NULL,
    policy_name TEXT NOT NULL DEFAULT '',
    trigger_ref TEXT,
    status TEXT NOT NULL CHECK (status IN ('running', 'soaking', 'halted', 'completed', 'cancelled')),
    current_ring INTEGER NOT NULL DEFAULT 1,
    package_set JSONB,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at TIMESTAMP(3)
);

CREATE INDEX IF NOT EXISTS rollouts_policy_created ON rollouts (policy_id, created_at DESC);
CREATE INDEX IF NOT EXISTS rollouts_active ON rollouts (status) WHERE status IN ('running', 'soaking', 'halted');

CREATE TABLE IF NOT EXISTS rollout_ring_hosts (
    id TEXT PRIMARY KEY,
    rollout_id TEXT NOT NULL REFERENCES rollouts(id) ON DELETE CASCADE,
    ring_ordinal INTEGER NOT NULL,
    ring_id TEXT REFERENCES rollout_rings(id) ON DELETE SET NULL,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'skipped')),
    patch_run_id TEXT REFERENCES patch_runs(id) ON DELETE SET NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (rollout_id, host_id)
);

CREATE INDEX IF NOT EXISTS rollout_ring_hosts_ring ON rollout_ring_hosts (rollout_id, ring_ordinal, status);
CREATE INDEX IF NOT EXISTS rollout_ring_hosts_patch_run ON rollout_ring_hosts (patch_run_id) WHERE patch_run_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS rollout_events (
    id TEXT PRIMARY KEY,
    rollout_id TEXT NOT NULL REFERENCES rollouts(id) ON DELETE CASCADE,
    event TEXT NOT NULL,
    host_id TEXT REFERENCES hosts(id) ON DELETE SET NULL,
    user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    detail JSONB,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS rollout_events_rollout_created ON rollout_events (rollout_id, created_at);

CREATE TABLE IF NOT EXISTS policy_fires (
    policy_id TEXT NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    fire_at TIMESTAMP(3) NOT NULL,
    rollout_id TEXT REFERENCES rollouts(id) ON DELETE SET NULL,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (policy_id, fire_at)
);

CREATE TABLE IF NOT EXISTS policy_upgrade_notes (
    id TEXT PRIMARY KEY DEFAULT gen_random_uuid()::TEXT,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    policy_id TEXT REFERENCES policies(id) ON DELETE SET NULL,
    policy_name TEXT NOT NULL,
    legacy_timing_kept BOOLEAN NOT NULL DEFAULT false,
    kind TEXT NOT NULL CHECK (kind IN ('multi_group')),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    acknowledged_at TIMESTAMP(3),
    UNIQUE (host_id, kind)
);

CREATE INDEX IF NOT EXISTS policy_upgrade_notes_open ON policy_upgrade_notes (created_at) WHERE acknowledged_at IS NULL;
