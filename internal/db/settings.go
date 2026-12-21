package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/m41den/deepwell/internal/crypto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Default runtime settings values.
const (
	DefaultUpstreamURL            = "https://huggingface.co"
	DefaultSyncSchedule           = "0 3 * * 0"
	DefaultGlobalSyncPolicy       = SyncPolicyPerRepo
	DefaultMetadataTTLSeconds     = 3600
	DefaultMaxConcurrentDownloads = 1
	DefaultMaxConcurrentJobs      = 1
	DefaultMaxParallelThreads     = 1
	DefaultDownloadSpeedLimitMBPS = 0.0
)

const (
	settingKeyUpstreamURL                   = "upstream_url"
	settingKeyHFToken                       = "hf_token"
	settingKeyHFTokenPreview                = "hf_token_preview"
	settingKeyPullThroughEnabled            = "pull_through_enabled"
	settingKeyPullThroughAllowlist          = "pull_through_allowlist"
	settingKeyPullThroughContinueOnDisconn  = "pull_through_continue_on_disconnect"
	settingKeyPullThroughMetadataTTLSeconds = "pull_through_metadata_ttl_seconds"
	settingKeyPullThroughMaxFileBytes       = "pull_through_max_file_bytes"
	settingKeyPullThroughMaxTotalBytes      = "pull_through_max_total_bytes"
	settingKeyAllowAnonymousHFRead          = "allow_anonymous_hf_read"
	settingKeyAllowAnonymousPullThrough     = "allow_anonymous_pull_through"
	settingKeyDefaultSyncSchedule           = "default_sync_schedule"
	settingKeyGlobalSyncPolicy              = "global_sync_policy"
	settingKeyMaxConcurrentDownloads        = "max_concurrent_downloads"
	settingKeyMaxConcurrentJobs             = "max_concurrent_jobs"
	settingKeyMaxParallelThreads            = "max_parallel_threads"
	settingKeyDownloadSpeedLimitMBPS        = "download_speed_limit_mbps"
)

// RuntimeSettings holds UI-mutable runtime settings persisted in SQLite.
// It enforces write-only secret hygiene: plaintext HF tokens are never exposed.
type RuntimeSettings struct {
	UpstreamURL                     string   `json:"upstream_url"`
	HasHFToken                      bool     `json:"has_hf_token"`
	HFTokenPreview                  string   `json:"hf_token_preview"`
	PullThroughEnabled              bool     `json:"pull_through_enabled"`
	PullThroughAllowlist            []string `json:"pull_through_allowlist"`
	PullThroughContinueOnDisconnect bool     `json:"pull_through_continue_on_disconnect"`
	PullThroughMetadataTTLSeconds   int      `json:"pull_through_metadata_ttl_seconds"`
	PullThroughMaxFileBytes         int64    `json:"pull_through_max_file_bytes"`
	PullThroughMaxTotalBytes        int64    `json:"pull_through_max_total_bytes"`
	AllowAnonymousHFRead            bool     `json:"allow_anonymous_hf_read"`
	AllowAnonymousPullThrough       bool     `json:"allow_anonymous_pull_through"`
	DefaultSyncSchedule             string   `json:"default_sync_schedule"`
	GlobalSyncPolicy                string   `json:"global_sync_policy"`
	MaxConcurrentDownloads          int      `json:"max_concurrent_downloads"`
	MaxConcurrentJobs               int      `json:"max_concurrent_jobs"`
	MaxParallelThreads              int      `json:"max_parallel_threads"`
	DownloadSpeedLimitMBPS          float64  `json:"download_speed_limit_mbps"`
}

// SecretUpdate models a partial update for a write-only secret field:
//   - omitted or "" keeps the existing secret (unless cleared by origin change)
//   - JSON null (or Clear: true) clears the stored secret
//   - non-empty string replaces the stored secret
type SecretUpdate struct {
	Set   bool
	Clear bool
	Value string
}

// SetSecret returns a SecretUpdate that replaces the stored secret with value.
func SetSecret(value string) SecretUpdate {
	return SecretUpdate{Set: true, Value: value}
}

// ClearSecret returns a SecretUpdate that clears the stored secret.
func ClearSecret() SecretUpdate {
	return SecretUpdate{Set: true, Clear: true}
}

// UnmarshalJSON implements json.Unmarshaler for three-state secret semantics.
func (s *SecretUpdate) UnmarshalJSON(data []byte) error {
	s.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		s.Clear = true
		s.Value = ""
		return nil
	}
	var val string
	if err := json.Unmarshal(trimmed, &val); err != nil {
		return fmt.Errorf("hf_token must be a string or null: %w", err)
	}
	s.Clear = false
	s.Value = strings.TrimSpace(val)
	return nil
}

// RuntimeSettingsUpdate represents a partial PATCH update to RuntimeSettings.
type RuntimeSettingsUpdate struct {
	UpstreamURL                     *string      `json:"upstream_url,omitempty"`
	HFToken                         SecretUpdate `json:"hf_token"`
	PullThroughEnabled              *bool        `json:"pull_through_enabled,omitempty"`
	PullThroughAllowlist            *[]string    `json:"pull_through_allowlist,omitempty"`
	PullThroughContinueOnDisconnect *bool        `json:"pull_through_continue_on_disconnect,omitempty"`
	PullThroughMetadataTTLSeconds   *int         `json:"pull_through_metadata_ttl_seconds,omitempty"`
	PullThroughMaxFileBytes         *int64       `json:"pull_through_max_file_bytes,omitempty"`
	PullThroughMaxTotalBytes        *int64       `json:"pull_through_max_total_bytes,omitempty"`
	AllowAnonymousHFRead            *bool        `json:"allow_anonymous_hf_read,omitempty"`
	AllowAnonymousPullThrough       *bool        `json:"allow_anonymous_pull_through,omitempty"`
	DefaultSyncSchedule             *string      `json:"default_sync_schedule,omitempty"`
	GlobalSyncPolicy                *string      `json:"global_sync_policy,omitempty"`
	MaxConcurrentDownloads          *int         `json:"max_concurrent_downloads,omitempty"`
	MaxConcurrentJobs               *int         `json:"max_concurrent_jobs,omitempty"`
	MaxParallelThreads              *int         `json:"max_parallel_threads,omitempty"`
	DownloadSpeedLimitMBPS          *float64     `json:"download_speed_limit_mbps,omitempty"`
}

// DefaultRuntimeSettings returns the baseline RuntimeSettings before DB overrides.
func DefaultRuntimeSettings() *RuntimeSettings {
	return &RuntimeSettings{
		UpstreamURL:                     DefaultUpstreamURL,
		HasHFToken:                      false,
		HFTokenPreview:                  "",
		PullThroughEnabled:              false,
		PullThroughAllowlist:            []string{},
		PullThroughContinueOnDisconnect: true,
		PullThroughMetadataTTLSeconds:   DefaultMetadataTTLSeconds,
		PullThroughMaxFileBytes:         0,
		PullThroughMaxTotalBytes:        0,
		AllowAnonymousHFRead:            true,
		AllowAnonymousPullThrough:       false,
		DefaultSyncSchedule:             DefaultSyncSchedule,
		GlobalSyncPolicy:                DefaultGlobalSyncPolicy,
		MaxConcurrentDownloads:          DefaultMaxConcurrentDownloads,
		MaxConcurrentJobs:               DefaultMaxConcurrentJobs,
		MaxParallelThreads:              DefaultMaxParallelThreads,
		DownloadSpeedLimitMBPS:          DefaultDownloadSpeedLimitMBPS,
	}
}

// URLOrigin extracts the normalized origin ("scheme://host[:port]") from rawURL,
// omitting default ports (:80 for http, :443 for https).
func URLOrigin(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("upstream_url must not be empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid upstream_url %q: %w", rawURL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("upstream_url scheme %q must be http or https", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("upstream_url %q must include a host", rawURL)
	}
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	// Bracket IPv6 literals when formatting the origin.
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return fmt.Sprintf("%s://%s:%s", scheme, host, port), nil
	}
	return fmt.Sprintf("%s://%s", scheme, host), nil
}

// MaskToken produces a non-sensitive display preview of an upstream token.
func MaskToken(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	if len(token) <= 8 {
		return "••••"
	}
	if strings.HasPrefix(token, "hf_") && len(token) >= 10 {
		return "hf_••••" + token[len(token)-4:]
	}
	return token[:3] + "••••" + token[len(token)-4:]
}

// GetRuntimeSettings loads persisted runtime settings merged over defaults.
// It never returns the plaintext HF token, only HasHFToken and HFTokenPreview.
func (d *Database) GetRuntimeSettings(ctx context.Context, vault *crypto.Vault) (*RuntimeSettings, error) {
	return getRuntimeSettingsTx(d.WithContext(ctx), vault)
}

func getRuntimeSettingsTx(tx *gorm.DB, vault *crypto.Vault) (*RuntimeSettings, error) {
	var rows []Setting
	if err := tx.Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}

	byKey := make(map[string]Setting, len(rows))
	for _, r := range rows {
		byKey[r.Key] = r
	}

	s := DefaultRuntimeSettings()

	if r, ok := byKey[settingKeyUpstreamURL]; ok && strings.TrimSpace(r.Value) != "" {
		s.UpstreamURL = strings.TrimRight(strings.TrimSpace(r.Value), "/")
	}
	if r, ok := byKey[settingKeyHFToken]; ok && strings.TrimSpace(r.Value) != "" {
		s.HasHFToken = true
		if prev, ok := byKey[settingKeyHFTokenPreview]; ok && prev.Value != "" {
			s.HFTokenPreview = prev.Value
		} else if vault != nil {
			if plain, err := vault.Decrypt(r.Value); err == nil {
				s.HFTokenPreview = MaskToken(plain)
			}
		}
	}
	if r, ok := byKey[settingKeyPullThroughEnabled]; ok {
		if b, err := strconv.ParseBool(r.Value); err == nil {
			s.PullThroughEnabled = b
		}
	}
	if r, ok := byKey[settingKeyPullThroughAllowlist]; ok && r.Value != "" {
		var list []string
		if err := json.Unmarshal([]byte(r.Value), &list); err == nil {
			if list == nil {
				list = []string{}
			}
			s.PullThroughAllowlist = list
		}
	}
	if r, ok := byKey[settingKeyPullThroughContinueOnDisconn]; ok {
		if b, err := strconv.ParseBool(r.Value); err == nil {
			s.PullThroughContinueOnDisconnect = b
		}
	}
	if r, ok := byKey[settingKeyPullThroughMetadataTTLSeconds]; ok {
		if n, err := strconv.Atoi(r.Value); err == nil && n >= 0 {
			s.PullThroughMetadataTTLSeconds = n
		}
	}
	if r, ok := byKey[settingKeyPullThroughMaxFileBytes]; ok {
		if n, err := strconv.ParseInt(r.Value, 10, 64); err == nil && n >= 0 {
			s.PullThroughMaxFileBytes = n
		}
	}
	if r, ok := byKey[settingKeyPullThroughMaxTotalBytes]; ok {
		if n, err := strconv.ParseInt(r.Value, 10, 64); err == nil && n >= 0 {
			s.PullThroughMaxTotalBytes = n
		}
	}
	if r, ok := byKey[settingKeyAllowAnonymousHFRead]; ok {
		if b, err := strconv.ParseBool(r.Value); err == nil {
			s.AllowAnonymousHFRead = b
		}
	}
	if r, ok := byKey[settingKeyAllowAnonymousPullThrough]; ok {
		if b, err := strconv.ParseBool(r.Value); err == nil {
			s.AllowAnonymousPullThrough = b
		}
	}
	if r, ok := byKey[settingKeyDefaultSyncSchedule]; ok {
		s.DefaultSyncSchedule = strings.TrimSpace(r.Value)
	}
	if r, ok := byKey[settingKeyGlobalSyncPolicy]; ok {
		pol := strings.TrimSpace(r.Value)
		if pol == SyncPolicyPerRepo || pol == SyncPolicyManualOnly {
			s.GlobalSyncPolicy = pol
		}
	}
	if r, ok := byKey[settingKeyMaxConcurrentDownloads]; ok {
		if n, err := strconv.Atoi(r.Value); err == nil && n >= 1 {
			s.MaxConcurrentDownloads = n
		}
	}
	if r, ok := byKey[settingKeyMaxConcurrentJobs]; ok {
		if n, err := strconv.Atoi(r.Value); err == nil && n >= 1 {
			s.MaxConcurrentJobs = n
		}
	}
	if r, ok := byKey[settingKeyMaxParallelThreads]; ok {
		if n, err := strconv.Atoi(r.Value); err == nil && n >= 1 {
			s.MaxParallelThreads = n
			s.MaxConcurrentDownloads = n
		}
	} else if _, ok := byKey[settingKeyMaxConcurrentDownloads]; ok {
		s.MaxParallelThreads = s.MaxConcurrentDownloads
	}
	if r, ok := byKey[settingKeyDownloadSpeedLimitMBPS]; ok {
		if f, err := strconv.ParseFloat(r.Value, 64); err == nil && f >= 0 {
			s.DownloadSpeedLimitMBPS = f
		}
	}

	return s, nil
}

// SaveRuntimeSettings applies a partial RuntimeSettingsUpdate transactionally.
//
// Origin-bound secret protection: if UpstreamURL changes origin (scheme://host[:port])
// and no new HFToken is supplied in the same update, the stored encrypted HF token
// is automatically cleared so credentials cannot be exfiltrated to another host.
func (d *Database) SaveRuntimeSettings(ctx context.Context, vault *crypto.Vault, update RuntimeSettingsUpdate) (*RuntimeSettings, error) {
	var result *RuntimeSettings

	err := d.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := getRuntimeSettingsTx(tx, vault)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		originChanged := false

		if update.UpstreamURL != nil {
			newURL := strings.TrimRight(strings.TrimSpace(*update.UpstreamURL), "/")
			newOrigin, err := URLOrigin(newURL)
			if err != nil {
				return err
			}
			oldOrigin, err := URLOrigin(current.UpstreamURL)
			if err != nil || oldOrigin != newOrigin {
				originChanged = true
			}
			if err := upsertSetting(tx, settingKeyUpstreamURL, newURL, false, now); err != nil {
				return err
			}
		}

		tokenValue := strings.TrimSpace(update.HFToken.Value)
		switch {
		case tokenValue != "":
			if vault == nil {
				return errors.New("vault is required to store hf_token")
			}
			enc, err := vault.Encrypt(tokenValue)
			if err != nil {
				return fmt.Errorf("encrypt hf_token: %w", err)
			}
			if err := upsertSetting(tx, settingKeyHFToken, enc, true, now); err != nil {
				return err
			}
			if err := upsertSetting(tx, settingKeyHFTokenPreview, MaskToken(tokenValue), false, now); err != nil {
				return err
			}
		case update.HFToken.Clear || originChanged:
			if err := deleteSettings(tx, settingKeyHFToken, settingKeyHFTokenPreview); err != nil {
				return err
			}
		}

		if update.PullThroughEnabled != nil {
			if err := upsertSetting(tx, settingKeyPullThroughEnabled, strconv.FormatBool(*update.PullThroughEnabled), false, now); err != nil {
				return err
			}
		}
		if update.PullThroughAllowlist != nil {
			cleaned := make([]string, 0, len(*update.PullThroughAllowlist))
			for _, pat := range *update.PullThroughAllowlist {
				if trimmed := strings.TrimSpace(pat); trimmed != "" {
					cleaned = append(cleaned, trimmed)
				}
			}
			raw, err := json.Marshal(cleaned)
			if err != nil {
				return fmt.Errorf("marshal pull_through_allowlist: %w", err)
			}
			if err := upsertSetting(tx, settingKeyPullThroughAllowlist, string(raw), false, now); err != nil {
				return err
			}
		}
		if update.PullThroughContinueOnDisconnect != nil {
			if err := upsertSetting(tx, settingKeyPullThroughContinueOnDisconn, strconv.FormatBool(*update.PullThroughContinueOnDisconnect), false, now); err != nil {
				return err
			}
		}
		if update.PullThroughMetadataTTLSeconds != nil {
			if *update.PullThroughMetadataTTLSeconds < 0 {
				return errors.New("pull_through_metadata_ttl_seconds must be >= 0")
			}
			if err := upsertSetting(tx, settingKeyPullThroughMetadataTTLSeconds, strconv.Itoa(*update.PullThroughMetadataTTLSeconds), false, now); err != nil {
				return err
			}
		}
		if update.PullThroughMaxFileBytes != nil {
			if *update.PullThroughMaxFileBytes < 0 {
				return errors.New("pull_through_max_file_bytes must be >= 0")
			}
			if err := upsertSetting(tx, settingKeyPullThroughMaxFileBytes, strconv.FormatInt(*update.PullThroughMaxFileBytes, 10), false, now); err != nil {
				return err
			}
		}
		if update.PullThroughMaxTotalBytes != nil {
			if *update.PullThroughMaxTotalBytes < 0 {
				return errors.New("pull_through_max_total_bytes must be >= 0")
			}
			if err := upsertSetting(tx, settingKeyPullThroughMaxTotalBytes, strconv.FormatInt(*update.PullThroughMaxTotalBytes, 10), false, now); err != nil {
				return err
			}
		}
		if update.AllowAnonymousHFRead != nil {
			if err := upsertSetting(tx, settingKeyAllowAnonymousHFRead, strconv.FormatBool(*update.AllowAnonymousHFRead), false, now); err != nil {
				return err
			}
		}
		if update.AllowAnonymousPullThrough != nil {
			if err := upsertSetting(tx, settingKeyAllowAnonymousPullThrough, strconv.FormatBool(*update.AllowAnonymousPullThrough), false, now); err != nil {
				return err
			}
		}
		if update.DefaultSyncSchedule != nil {
			if err := upsertSetting(tx, settingKeyDefaultSyncSchedule, strings.TrimSpace(*update.DefaultSyncSchedule), false, now); err != nil {
				return err
			}
		}
		if update.GlobalSyncPolicy != nil {
			pol := strings.TrimSpace(*update.GlobalSyncPolicy)
			if pol != SyncPolicyPerRepo && pol != SyncPolicyManualOnly {
				return fmt.Errorf("invalid global_sync_policy %q", pol)
			}
			if err := upsertSetting(tx, settingKeyGlobalSyncPolicy, pol, false, now); err != nil {
				return err
			}
		}
		if update.MaxConcurrentDownloads != nil {
			if *update.MaxConcurrentDownloads < 1 {
				return errors.New("max_concurrent_downloads must be >= 1")
			}
			if err := upsertSetting(tx, settingKeyMaxConcurrentDownloads, strconv.Itoa(*update.MaxConcurrentDownloads), false, now); err != nil {
				return err
			}
			if update.MaxParallelThreads == nil {
				if err := upsertSetting(tx, settingKeyMaxParallelThreads, strconv.Itoa(*update.MaxConcurrentDownloads), false, now); err != nil {
					return err
				}
			}
		}
		if update.MaxConcurrentJobs != nil {
			if *update.MaxConcurrentJobs < 1 {
				return errors.New("max_concurrent_jobs must be >= 1")
			}
			if err := upsertSetting(tx, settingKeyMaxConcurrentJobs, strconv.Itoa(*update.MaxConcurrentJobs), false, now); err != nil {
				return err
			}
		}
		if update.MaxParallelThreads != nil {
			if *update.MaxParallelThreads < 1 {
				return errors.New("max_parallel_threads must be >= 1")
			}
			if err := upsertSetting(tx, settingKeyMaxParallelThreads, strconv.Itoa(*update.MaxParallelThreads), false, now); err != nil {
				return err
			}
			if err := upsertSetting(tx, settingKeyMaxConcurrentDownloads, strconv.Itoa(*update.MaxParallelThreads), false, now); err != nil {
				return err
			}
		}
		if update.DownloadSpeedLimitMBPS != nil {
			if *update.DownloadSpeedLimitMBPS < 0 {
				return errors.New("download_speed_limit_mbps must be >= 0")
			}
			if err := upsertSetting(tx, settingKeyDownloadSpeedLimitMBPS, strconv.FormatFloat(*update.DownloadSpeedLimitMBPS, 'f', -1, 64), false, now); err != nil {
				return err
			}
		}

		result, err = getRuntimeSettingsTx(tx, vault)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// GetDecryptedHFToken decrypts and returns the stored upstream Hugging Face token,
// or an empty string if no token is configured.
func (d *Database) GetDecryptedHFToken(ctx context.Context, vault *crypto.Vault) (string, error) {
	var row Setting
	err := d.WithContext(ctx).Where("key = ?", settingKeyHFToken).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load hf_token: %w", err)
	}
	if strings.TrimSpace(row.Value) == "" {
		return "", nil
	}
	if !row.Encrypted {
		return row.Value, nil
	}
	if vault == nil {
		return "", errors.New("vault is required to decrypt hf_token")
	}
	plain, err := vault.Decrypt(row.Value)
	if err != nil {
		return "", fmt.Errorf("decrypt hf_token: %w", err)
	}
	return plain, nil
}

// GetUpstreamCredentials returns the current upstream URL and decrypted HF token
// for use by upstream.UpstreamClient.
func (d *Database) GetUpstreamCredentials(ctx context.Context, vault *crypto.Vault) (upstreamURL, hfToken string, err error) {
	settings, err := d.GetRuntimeSettings(ctx, vault)
	if err != nil {
		return "", "", err
	}
	tok, err := d.GetDecryptedHFToken(ctx, vault)
	if err != nil {
		return "", "", err
	}
	return settings.UpstreamURL, tok, nil
}

func upsertSetting(tx *gorm.DB, key, value string, encrypted bool, now time.Time) error {
	row := Setting{
		Key:       key,
		Value:     value,
		Encrypted: encrypted,
		UpdatedAt: now,
	}
	if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
		return fmt.Errorf("upsert setting %q: %w", key, err)
	}
	return nil
}

func deleteSettings(tx *gorm.DB, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	if err := tx.Where("key IN ?", keys).Delete(&Setting{}).Error; err != nil {
		return fmt.Errorf("delete settings %v: %w", keys, err)
	}
	return nil
}
