package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppPort           string
	DatabaseURLValue  string
	DatabaseURLFile   string
	DBHost            string
	DBPort            string
	DBUser            string
	DBPassword        string
	DBName            string
	DBSSLMode         string
	DBMaxOpenConns    int
	DBMaxIdleConns    int
	DBConnMaxLifetime time.Duration
	DBConnMaxIdleTime time.Duration
	StepLeaseSeconds  int
	WorkerStatusAddr  string

	ExecutionBackend                       string
	ExecutionDefaultImage                  string
	ExecutionWorkspaceRoot                 string
	WorkerKubernetesNamespace              string
	WorkerKubernetesKubeconfig             string
	WorkerKubernetesMaxInFlightJobs        int
	WorkerKubernetesHelperImage            string
	WorkerKubernetesInternalAPIURL         string
	WorkerKubernetesTestStepNodes          string
	WorkspaceHelperCapabilityEnabled       bool
	WorkspaceHelperKubeconfig              string
	WorkspaceHelperServiceAccount          string
	WorkspaceHelperCapabilitySecret        string
	WorkspaceHelperCapabilitySecretFile    string
	WorkspaceHelperMaxUploadSizeMB         int
	WorkspaceRevisionMaxUploadSizeMB       int
	WorkspaceRevisionMaxUncompressedSizeMB int
	WorkspaceRevisionMaxArchiveEntries     int
	WorkspaceHelperCacheMaxUploadSizeMB    int
	CacheArchiveMaxUncompressedSizeMB      int
	CacheArchiveMaxEntries                 int
	WorkspaceRevisionStorageRoot           string
	WorkspaceRevisionStorageProvider       string
	WorkspaceRevisionGCSBucket             string
	WorkspaceRevisionGCSPrefix             string
	WorkspaceRevisionStorageStrict         bool
	KubernetesCacheHelperEnabled           bool
	KubernetesArtifactHelperEnabled        bool
	WorkerCacheStorageProvider             string
	WorkerCacheStorageRoot                 string
	WorkerCacheMaxSizeMB                   int
	WorkerCacheStorageStrict               bool
	WorkerCacheGCSBucket                   string
	WorkerCacheGCSPrefix                   string
	WorkerCacheGCSProject                  string
	MountDockerSocket                      bool
	ArtifactStorageRoot                    string
	ArtifactStorageProvider                string
	ArtifactStorageStrict                  bool
	ArtifactGCSBucket                      string
	ArtifactGCSPrefix                      string
	ArtifactGCSProject                     string
	CloudBuildProject                      string
	CloudBuildLocation                     string
	CloudBuildMachineType                  string
	CloudBuildRuntimeServiceAccount        string
	CloudBuildArtifactRegistryRepository   string
	CloudBuildSourceBucket                 string
	CloudBuildSourcePrefix                 string
	PushEventSecret                        string
	GitHubWebhookSecret                    string
	GitHubStatusToken                      string
	AuthMode                               string
	BootstrapAdminEmails                   string
	OIDCIssuerURL                          string
	OIDCClientID                           string
	OIDCClientSecret                       string
	OIDCClientSecretFile                   string
	OIDCRedirectURL                        string
	OIDCScopes                             string
	SessionSecret                          string
	SessionSecretFile                      string
	SessionCookieName                      string
	SessionCookieSecure                    bool
	SessionCookieSameSite                  string
	AuthPostLoginRedirectURL               string
	AuthPostLogoutRedirectURL              string
	EmailNotificationsEnabled              bool
	EmailNotificationRecipients            string
	NotificationRecoveryInterval           time.Duration
	NotificationRecoveryBatchSize          int
	SCMStatusRecoveryInterval              time.Duration
	SCMStatusRecoveryBatchSize             int
	SMTPHost                               string
	SMTPPort                               string
	SMTPUsername                           string
	SMTPPassword                           string
	SMTPFromAddress                        string
	PublicURL                              string
}

func Load() Config {
	oidcRedirectURL := getEnv("OIDC_REDIRECT_URL", "")
	return Config{
		AppPort:           getEnv("APP_PORT", "8080"),
		DatabaseURLValue:  getEnv("DATABASE_URL", ""),
		DatabaseURLFile:   getEnv("DATABASE_URL_FILE", ""),
		DBHost:            getEnv("DB_HOST", "localhost"),
		DBPort:            getEnv("DB_PORT", "5432"),
		DBUser:            getEnv("DB_USER", "coyote"),
		DBPassword:        getEnv("DB_PASSWORD", "coyote"),
		DBName:            getEnv("DB_NAME", "coyote_ci"),
		DBSSLMode:         getEnv("DB_SSLMODE", "disable"),
		DBMaxOpenConns:    getEnvInt("DB_MAX_OPEN_CONNS", 10),
		DBMaxIdleConns:    getEnvInt("DB_MAX_IDLE_CONNS", 5),
		DBConnMaxLifetime: getEnvDuration("DB_CONN_MAX_LIFETIME", 30*time.Minute),
		DBConnMaxIdleTime: getEnvDuration("DB_CONN_MAX_IDLE_TIME", 5*time.Minute),
		StepLeaseSeconds:  getEnvInt("WORKER_STEP_LEASE_SECONDS", 45),
		WorkerStatusAddr:  getEnv("WORKER_STATUS_ADDR", ""),

		ExecutionBackend:                       getEnv("WORKER_EXECUTION_BACKEND", "docker"),
		ExecutionDefaultImage:                  getEnv("WORKER_EXECUTION_DEFAULT_IMAGE", "alpine:3.20"),
		ExecutionWorkspaceRoot:                 getEnv("WORKER_EXECUTION_WORKSPACE_ROOT", filepath.Join(os.TempDir(), "coyote-builds")),
		WorkerKubernetesNamespace:              getEnv("WORKER_KUBERNETES_NAMESPACE", "default"),
		WorkerKubernetesKubeconfig:             getEnv("WORKER_KUBERNETES_KUBECONFIG", getEnv("KUBECONFIG", "")),
		WorkerKubernetesMaxInFlightJobs:        getEnvPositiveInt("WORKER_KUBERNETES_MAX_IN_FLIGHT_JOBS", 1),
		WorkerKubernetesHelperImage:            getEnv("WORKER_KUBERNETES_HELPER_IMAGE", ""),
		WorkerKubernetesInternalAPIURL:         getEnv("WORKER_KUBERNETES_INTERNAL_API_URL", ""),
		WorkerKubernetesTestStepNodes:          getEnv("WORKER_KUBERNETES_TEST_STEP_NODES", ""),
		WorkspaceHelperCapabilityEnabled:       getEnvBool("COYOTE_WORKSPACE_HELPER_ENABLED", false),
		WorkspaceHelperKubeconfig:              getEnv("COYOTE_WORKSPACE_HELPER_KUBECONFIG", ""),
		WorkspaceHelperServiceAccount:          getEnv("COYOTE_WORKSPACE_HELPER_SERVICE_ACCOUNT", "coyote-workspace-helper"),
		WorkspaceHelperCapabilitySecret:        getEnv("COYOTE_WORKSPACE_HELPER_CAPABILITY_SECRET", ""),
		WorkspaceHelperCapabilitySecretFile:    getEnv("COYOTE_WORKSPACE_HELPER_CAPABILITY_SECRET_FILE", ""),
		WorkspaceHelperMaxUploadSizeMB:         getEnvInt("COYOTE_WORKSPACE_HELPER_MAX_UPLOAD_SIZE_MB", 1024),
		WorkspaceRevisionMaxUploadSizeMB:       getEnvInt("COYOTE_WORKSPACE_REVISION_MAX_UPLOAD_SIZE_MB", 2048),
		WorkspaceRevisionMaxUncompressedSizeMB: getEnvIntFallback("COYOTE_WORKSPACE_REVISION_MAX_UNCOMPRESSED_SIZE_MB", "COYOTE_WORKSPACE_HELPER_MAX_UNCOMPRESSED_SIZE_MB", 4096),
		WorkspaceRevisionMaxArchiveEntries:     getEnvIntFallback("COYOTE_WORKSPACE_REVISION_MAX_ARCHIVE_ENTRIES", "COYOTE_WORKSPACE_HELPER_MAX_ARCHIVE_ENTRIES", 100000),
		WorkspaceHelperCacheMaxUploadSizeMB:    getEnvInt("COYOTE_WORKSPACE_HELPER_CACHE_MAX_UPLOAD_SIZE_MB", 10240),
		CacheArchiveMaxUncompressedSizeMB:      getEnvIntFallback("COYOTE_WORKSPACE_HELPER_CACHE_MAX_UNCOMPRESSED_SIZE_MB", "COYOTE_WORKSPACE_HELPER_MAX_UNCOMPRESSED_SIZE_MB", 4096),
		CacheArchiveMaxEntries:                 getEnvIntFallback("COYOTE_WORKSPACE_HELPER_CACHE_MAX_ARCHIVE_ENTRIES", "COYOTE_WORKSPACE_HELPER_MAX_ARCHIVE_ENTRIES", 100000),
		WorkspaceRevisionStorageRoot:           getEnv("COYOTE_WORKSPACE_REVISION_STORAGE_ROOT", ""),
		WorkspaceRevisionStorageProvider:       getEnv("WORKSPACE_REVISION_STORAGE_PROVIDER", ""),
		WorkspaceRevisionGCSBucket:             getEnv("WORKSPACE_REVISION_GCS_BUCKET", ""),
		WorkspaceRevisionGCSPrefix:             getEnv("WORKSPACE_REVISION_GCS_PREFIX", ""),
		WorkspaceRevisionStorageStrict:         getEnvBool("WORKSPACE_REVISION_STORAGE_STRICT", false),
		KubernetesCacheHelperEnabled:           getEnvBool("COYOTE_KUBERNETES_CACHE_HELPER_ENABLED", false),
		KubernetesArtifactHelperEnabled:        getEnvBool("COYOTE_KUBERNETES_ARTIFACT_HELPER_ENABLED", false),
		WorkerCacheStorageProvider:             getEnv("WORKER_CACHE_STORAGE_PROVIDER", ""),
		WorkerCacheStorageRoot:                 getEnv("WORKER_CACHE_STORAGE_ROOT", filepath.Join(os.TempDir(), "coyote-cache")),
		WorkerCacheMaxSizeMB:                   getEnvInt("CACHE_MAX_SIZE_MB", 10240),
		WorkerCacheStorageStrict:               getEnvBool("WORKER_CACHE_STORAGE_STRICT", false),
		WorkerCacheGCSBucket:                   getEnv("WORKER_CACHE_GCS_BUCKET", ""),
		WorkerCacheGCSPrefix:                   getEnv("WORKER_CACHE_GCS_PREFIX", ""),
		WorkerCacheGCSProject:                  getEnv("WORKER_CACHE_GCS_PROJECT", ""),
		MountDockerSocket:                      getEnvBool("WORKER_MOUNT_DOCKER_SOCKET", false),
		ArtifactStorageRoot:                    getEnv("ARTIFACT_STORAGE_ROOT", filepath.Join(os.TempDir(), "coyote-artifacts")),
		ArtifactStorageProvider:                getEnv("ARTIFACT_STORAGE_PROVIDER", "filesystem"),
		ArtifactStorageStrict:                  getEnvBool("ARTIFACT_STORAGE_STRICT", false),
		ArtifactGCSBucket:                      getEnv("ARTIFACT_GCS_BUCKET", ""),
		ArtifactGCSPrefix:                      getEnv("ARTIFACT_GCS_PREFIX", ""),
		ArtifactGCSProject:                     getEnv("ARTIFACT_GCS_PROJECT", ""),
		CloudBuildProject:                      getEnv("CLOUD_BUILD_PROJECT", getEnv("GOOGLE_CLOUD_PROJECT", "")),
		CloudBuildLocation:                     getEnv("CLOUD_BUILD_LOCATION", ""),
		CloudBuildMachineType:                  getEnv("CLOUD_BUILD_MACHINE_TYPE", ""),
		CloudBuildRuntimeServiceAccount:        getEnv("CLOUD_BUILD_RUNTIME_SERVICE_ACCOUNT", ""),
		CloudBuildArtifactRegistryRepository:   getEnv("CLOUD_BUILD_ARTIFACT_REGISTRY_REPOSITORY", ""),
		CloudBuildSourceBucket:                 getEnv("CLOUD_BUILD_SOURCE_BUCKET", ""),
		CloudBuildSourcePrefix:                 getEnv("CLOUD_BUILD_SOURCE_PREFIX", "coyote-sources"),
		PushEventSecret:                        getEnv("PUSH_EVENT_SECRET", ""),
		GitHubWebhookSecret:                    getEnv("GITHUB_WEBHOOK_SECRET", getEnv("PUSH_EVENT_SECRET", "")),
		GitHubStatusToken:                      getEnv("GITHUB_STATUS_TOKEN", ""),
		AuthMode:                               getEnv("AUTH_MODE", "disabled"),
		BootstrapAdminEmails:                   getEnv("BOOTSTRAP_ADMIN_EMAILS", ""),
		OIDCIssuerURL:                          getEnv("OIDC_ISSUER_URL", ""),
		OIDCClientID:                           getEnv("OIDC_CLIENT_ID", ""),
		OIDCClientSecret:                       getEnv("OIDC_CLIENT_SECRET", ""),
		OIDCClientSecretFile:                   getEnv("OIDC_CLIENT_SECRET_FILE", ""),
		OIDCRedirectURL:                        oidcRedirectURL,
		OIDCScopes:                             getEnv("OIDC_SCOPES", "openid email profile"),
		SessionSecret:                          getEnv("SESSION_SECRET", ""),
		SessionSecretFile:                      getEnv("SESSION_SECRET_FILE", ""),
		SessionCookieName:                      getEnv("SESSION_COOKIE_NAME", "coyote_session"),
		SessionCookieSecure:                    getEnvBool("SESSION_COOKIE_SECURE", defaultSessionCookieSecure(oidcRedirectURL)),
		SessionCookieSameSite:                  getEnv("SESSION_COOKIE_SAME_SITE", "lax"),
		AuthPostLoginRedirectURL:               getEnv("AUTH_POST_LOGIN_REDIRECT_URL", ""),
		AuthPostLogoutRedirectURL:              getEnv("AUTH_POST_LOGOUT_REDIRECT_URL", ""),
		EmailNotificationsEnabled:              getEnvBool("EMAIL_NOTIFICATIONS_ENABLED", true),
		EmailNotificationRecipients:            getEnv("EMAIL_NOTIFICATION_RECIPIENTS", "dev@localhost"),
		NotificationRecoveryInterval:           getEnvDuration("NOTIFICATION_RECOVERY_INTERVAL", 15*time.Second),
		NotificationRecoveryBatchSize:          getEnvInt("NOTIFICATION_RECOVERY_BATCH_SIZE", 25),
		SCMStatusRecoveryInterval:              getEnvDuration("SCM_STATUS_RECOVERY_INTERVAL", 15*time.Second),
		SCMStatusRecoveryBatchSize:             getEnvInt("SCM_STATUS_RECOVERY_BATCH_SIZE", 25),
		SMTPHost:                               getEnv("SMTP_HOST", "mailpit"),
		SMTPPort:                               getEnv("SMTP_PORT", "1025"),
		SMTPUsername:                           getEnv("SMTP_USERNAME", ""),
		SMTPPassword:                           getEnv("SMTP_PASSWORD", ""),
		SMTPFromAddress:                        getEnv("SMTP_FROM_ADDRESS", "coyote-ci@localhost"),
		PublicURL:                              normalizePublicURL(getEnv("COYOTE_PUBLIC_URL", getEnv("APP_BASE_URL", ""))),
	}
}

func (c Config) DatabaseURL() (string, error) {
	if databaseURLFile := strings.TrimSpace(c.DatabaseURLFile); databaseURLFile != "" {
		contents, err := os.ReadFile(databaseURLFile)
		if err != nil {
			return "", fmt.Errorf("read DATABASE_URL_FILE %q: %w", databaseURLFile, err)
		}
		if databaseURL := strings.TrimSpace(string(contents)); databaseURL != "" {
			return databaseURL, nil
		}
		return "", fmt.Errorf("DATABASE_URL_FILE %q is empty", databaseURLFile)
	}

	if databaseURL := strings.TrimSpace(c.DatabaseURLValue); databaseURL != "" {
		return databaseURL, nil
	}

	return fmt.Sprintf(
		"postgres://%s:%s@%s:%s/%s?sslmode=%s",
		c.DBUser,
		c.DBPassword,
		c.DBHost,
		c.DBPort,
		c.DBName,
		c.DBSSLMode,
	), nil
}

func (c Config) UsesDatabaseURL() bool {
	return strings.TrimSpace(c.DatabaseURLFile) != "" || strings.TrimSpace(c.DatabaseURLValue) != ""
}

func (c Config) WorkspaceHelperCapabilitySecretValue() (string, error) {
	return secretValue(c.WorkspaceHelperCapabilitySecret, c.WorkspaceHelperCapabilitySecretFile, "COYOTE_WORKSPACE_HELPER_CAPABILITY_SECRET_FILE")
}

func (c Config) OIDCClientSecretValue() (string, error) {
	return secretValue(c.OIDCClientSecret, c.OIDCClientSecretFile, "OIDC_CLIENT_SECRET_FILE")
}

func (c Config) SessionSecretValue() (string, error) {
	return secretValue(c.SessionSecret, c.SessionSecretFile, "SESSION_SECRET_FILE")
}

func secretValue(value string, file string, fileVariable string) (string, error) {
	if secretFile := strings.TrimSpace(file); secretFile != "" {
		contents, err := os.ReadFile(secretFile)
		if err != nil {
			return "", fmt.Errorf("read %s %q: %w", fileVariable, secretFile, err)
		}
		if secret := strings.TrimSpace(string(contents)); secret != "" {
			return secret, nil
		}
		return "", fmt.Errorf("%s %q is empty", fileVariable, secretFile)
	}
	return strings.TrimSpace(value), nil
}

func (c Config) DatabaseConfigMode() string {
	if strings.TrimSpace(c.DatabaseURLFile) != "" {
		return "DATABASE_URL_FILE"
	}
	if strings.TrimSpace(c.DatabaseURLValue) != "" {
		return "DATABASE_URL"
	}
	return "discrete DB_* settings"
}

func getEnv(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}

func getEnvInt(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}

	return parsed
}

func getEnvPositiveInt(key string, fallback int) int {
	value := getEnvInt(key, fallback)
	if value < 1 {
		return fallback
	}
	return value
}

func getEnvIntFallback(key string, legacyKey string, fallback int) int {
	if value := os.Getenv(key); value != "" {
		return getEnvInt(key, fallback)
	}
	return getEnvInt(legacyKey, fallback)
}

func getEnvBool(key string, fallback bool) bool {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func defaultSessionCookieSecure(redirectURL string) bool {
	parsed, parseErr := url.Parse(strings.TrimSpace(redirectURL))
	if parseErr != nil || parsed == nil {
		return true
	}
	host := strings.ToLower(parsed.Hostname())
	if parsed.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1") {
		return false
	}
	return true
}

func normalizePublicURL(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	return strings.TrimRight(trimmed, "/")
}
