package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
)

// SettingsStore provides settings access.
type SettingsStore struct {
	db           database.DBProvider
	signInPolicy SignInPolicyFunc
}

// NewSettingsStore creates a new settings store.
func NewSettingsStore(db database.DBProvider) *SettingsStore {
	return &SettingsStore{db: db}
}

// GetFirst returns the first (and typically only) settings row.
func (s *SettingsStore) GetFirst(ctx context.Context) (*models.Settings, error) {
	d := s.db.DB(ctx)
	setting, err := d.Queries.GetFirstSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := dbSettingToModel(setting)
	return &out, nil
}

// Update updates settings by ID.
func (s *SettingsStore) Update(ctx context.Context, settings *models.Settings) error {
	d := s.db.DB(ctx)
	arg := settingsToUpdateParams(settings)
	return d.Queries.UpdateSettings(ctx, arg)
}

func (s *SettingsStore) RecordVersionCheck(ctx context.Context, settingsID string, checkedAt time.Time, latest *string, updateAvailable bool) error {
	arg := db.RecordSettingsVersionCheckParams{ID: settingsID, LastUpdateCheck: pgtime.From(checkedAt), LatestVersion: latest}
	if latest != nil {
		arg.UpdateAvailable = &updateAvailable
	}
	return s.db.DB(ctx).Queries.RecordSettingsVersionCheck(ctx, arg)
}

func (s *SettingsStore) RecordMetricsSent(ctx context.Context, settingsID string, sentAt time.Time) error {
	return s.db.DB(ctx).Queries.RecordSettingsMetricsSent(ctx, db.RecordSettingsMetricsSentParams{ID: settingsID, MetricsLastSent: pgtime.From(sentAt)})
}

// UpdateConfigKey updates a single config key. Key must be one of the DB-backed config keys.
// current is used to preserve values for fields not being updated (e.g. default_user_role).
func (s *SettingsStore) UpdateConfigKey(ctx context.Context, settingsID, key string, value interface{}, current *models.Settings) error {
	d := s.db.DB(ctx)
	arg := db.UpdateSettingsConfigParams{ID: settingsID}
	// Preserve default_user_role when not updating it (COALESCE needs a value when param is non-nullable)
	if key != "DEFAULT_USER_ROLE" {
		if current != nil {
			arg.DefaultUserRole = current.DefaultUserRole
		} else {
			arg.DefaultUserRole = "user"
		}
	}
	switch key {
	case "MAX_LOGIN_ATTEMPTS":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.MaxLoginAttempts = &v
	case "LOCKOUT_DURATION_MINUTES":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.LockoutDurationMinutes = &v
	case "SESSION_INACTIVITY_TIMEOUT_MINUTES":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.SessionInactivityTimeoutMinutes = &v
	case "PATCH_RUN_STALL_TIMEOUT_MIN":
		v, ok := toInt32(value)
		if !ok {
			return errors.New("PATCH_RUN_STALL_TIMEOUT_MIN requires an integer value")
		}
		// Mirror the env-loader minimum: anything below 5 risks killing
		// patch runs that are still legitimately starting on slow hosts.
		if v < 5 {
			return errors.New("PATCH_RUN_STALL_TIMEOUT_MIN must be at least 5")
		}
		arg.PatchRunStallTimeoutMinutes = &v
	case "AGENT_REPORTS_RETENTION_DAYS":
		v, ok := toInt32(value)
		if !ok {
			return errors.New("AGENT_REPORTS_RETENTION_DAYS requires an integer value")
		}
		// Mirror env-loader bounds (see config.clampAgentReportsRetentionDays).
		// Floor 7 days protects "what happened last week" forensics; ceiling
		// 365 days keeps the table from growing unbounded on busy fleets.
		if v < 7 {
			return errors.New("AGENT_REPORTS_RETENTION_DAYS must be at least 7")
		}
		if v > 365 {
			return errors.New("AGENT_REPORTS_RETENTION_DAYS must be at most 365")
		}
		arg.AgentReportsRetentionDays = &v
	case "TFA_MAX_REMEMBER_SESSIONS":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.TfaMaxRememberSessions = &v
	case "PASSWORD_MIN_LENGTH":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.PasswordMinLength = &v
	case "PASSWORD_REQUIRE_UPPERCASE":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.PasswordRequireUppercase = &v
	case "PASSWORD_REQUIRE_LOWERCASE":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.PasswordRequireLowercase = &v
	case "PASSWORD_REQUIRE_NUMBER":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.PasswordRequireNumber = &v
	case "PASSWORD_REQUIRE_SPECIAL":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.PasswordRequireSpecial = &v
	case "ENABLE_HSTS":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.EnableHsts = &v
	case "REBOOTS_ENABLED":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.RebootsEnabled = &v
	case "JSON_BODY_LIMIT":
		v, ok := toStr(value)
		if !ok {
			return fmt.Errorf("%s requires a string value", key)
		}
		if err := config.ValidateBodyLimit(key, v); err != nil {
			return err
		}
		arg.JsonBodyLimit = &v
	case "AGENT_UPDATE_BODY_LIMIT":
		v, ok := toStr(value)
		if !ok {
			return fmt.Errorf("%s requires a string value", key)
		}
		if err := config.ValidateBodyLimit(key, v); err != nil {
			return err
		}
		arg.AgentUpdateBodyLimit = &v
	case "COMPLIANCE_BODY_LIMIT":
		v, ok := toStr(value)
		if !ok {
			return fmt.Errorf("%s requires a string value", key)
		}
		if err := config.ValidateBodyLimit(key, v); err != nil {
			return err
		}
		arg.ComplianceBodyLimit = &v
	case "AGENT_PING_BODY_LIMIT":
		v, ok := toStr(value)
		if !ok {
			return fmt.Errorf("%s requires a string value", key)
		}
		if err := config.ValidateBodyLimit(key, v); err != nil {
			return err
		}
		arg.AgentPingBodyLimit = &v
	case "DB_TRANSACTION_LONG_TIMEOUT":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.DbTransactionLongTimeout = &v
	case "CORS_ORIGIN":
		v, ok := toStr(value)
		if !ok {
			return errors.New("CORS_ORIGIN requires a string value")
		}
		arg.CorsOrigin = &v
	case "ENABLE_LOGGING":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.EnableLogging = &v
	case "LOG_LEVEL":
		v, ok := toStr(value)
		if !ok {
			return errors.New("LOG_LEVEL requires a string value")
		}
		arg.LogLevel = &v
	case "TIMEZONE":
		v, ok := toStr(value)
		if !ok {
			return errors.New("TIMEZONE requires a string value")
		}
		arg.Timezone = &v
	case "JWT_EXPIRES_IN":
		v, ok := toStr(value)
		if !ok {
			return errors.New("JWT_EXPIRES_IN requires a string value (e.g. 1h, 30m)")
		}
		if err := config.ValidateJWTExpiresIn(v); err != nil {
			return err
		}
		arg.JwtExpiresIn = &v
	case "AUTH_BROWSER_SESSION_COOKIES":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.AuthBrowserSessionCookies = &v
	case "MAX_TFA_ATTEMPTS":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.MaxTfaAttempts = &v
	case "TFA_LOCKOUT_DURATION_MINUTES":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.TfaLockoutDurationMinutes = &v
	case "TFA_REMEMBER_ME_EXPIRES_IN":
		v, ok := toStr(value)
		if !ok {
			return errors.New("TFA_REMEMBER_ME_EXPIRES_IN requires a string value (e.g. 30d, 7d)")
		}
		arg.TfaRememberMeExpiresIn = &v
	case "DEFAULT_USER_ROLE":
		v, ok := toStr(value)
		if !ok {
			return errors.New("DEFAULT_USER_ROLE requires a string value")
		}
		arg.DefaultUserRole = strings.TrimSpace(v)
	case "TRUST_PROXY":
		v, ok := toBool(value)
		if !ok {
			return fmt.Errorf("%s requires a true/false value", key)
		}
		arg.TrustProxy = &v
	case "RATE_LIMIT_WINDOW_MS":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.RateLimitWindowMs = &v
	case "RATE_LIMIT_MAX":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.RateLimitMax = &v
	case "AUTH_RATE_LIMIT_WINDOW_MS":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.AuthRateLimitWindowMs = &v
	case "AUTH_RATE_LIMIT_MAX":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.AuthRateLimitMax = &v
	case "AGENT_RATE_LIMIT_WINDOW_MS":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.AgentRateLimitWindowMs = &v
	case "AGENT_RATE_LIMIT_MAX":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.AgentRateLimitMax = &v
	case "PASSWORD_RATE_LIMIT_WINDOW_MS":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.PasswordRateLimitWindowMs = &v
	case "PASSWORD_RATE_LIMIT_MAX":
		v, ok := toInt32(value)
		if !ok {
			return fmt.Errorf("%s requires an integer value", key)
		}
		arg.PasswordRateLimitMax = &v
	default:
		return errors.New("unknown config key")
	}
	return d.Queries.UpdateSettingsConfig(ctx, arg)
}

func toInt32(v interface{}) (int32, bool) {
	switch x := v.(type) {
	case int:
		return int32(x), true
	case int64:
		return int32(x), true
	case float64:
		return int32(x), true
	case string:
		n, err := strconv.ParseInt(x, 10, 32)
		if err != nil {
			return 0, false
		}
		return int32(n), true
	}
	return 0, false
}

func toBool(v interface{}) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		return strings.EqualFold(x, "true") || x == "1", true
	}
	return false, false
}

func toStr(v interface{}) (string, bool) {
	if s, ok := v.(string); ok {
		return s, true
	}
	return "", false
}
