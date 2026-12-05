package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	defaultWorkspaceRoot := filepath.Join(os.TempDir(), "coyote-builds")
	defaultCacheRoot := filepath.Join(os.TempDir(), "coyote-cache")
	defaultArtifactRoot := filepath.Join(os.TempDir(), "coyote-artifacts")

	tests := []struct {
		name      string
		env       map[string]string
		expected  Config
		useNoEnvs bool
	}{
		{
			name: "uses defaults when env is unset",
			env: map[string]string{
				"APP_PORT":                             "",
				"DATABASE_URL":                         "",
				"DB_HOST":                              "",
				"DB_PORT":                              "",
				"DB_USER":                              "",
				"DB_PASSWORD":                          "",
				"DB_NAME":                              "",
				"DB_SSLMODE":                           "",
				"DB_MAX_OPEN_CONNS":                    "",
				"DB_MAX_IDLE_CONNS":                    "",
				"DB_CONN_MAX_LIFETIME":                 "",
				"DB_CONN_MAX_IDLE_TIME":                "",
				"WORKER_STEP_LEASE_SECONDS":            "",
				"WORKER_STATUS_ADDR":                   "",
				"WORKER_EXECUTION_BACKEND":             "",
				"WORKER_EXECUTION_DEFAULT_IMAGE":       "",
				"WORKER_EXECUTION_WORKSPACE_ROOT":      "",
				"WORKER_KUBERNETES_NAMESPACE":          "",
				"WORKER_KUBERNETES_KUBECONFIG":         "",
				"WORKER_KUBERNETES_MAX_IN_FLIGHT_JOBS": "",
				"COYOTE_WORKSPACE_REVISION_MAX_UPLOAD_SIZE_MB":       "",
				"COYOTE_WORKSPACE_REVISION_MAX_UNCOMPRESSED_SIZE_MB": "",
				"COYOTE_WORKSPACE_REVISION_MAX_ARCHIVE_ENTRIES":      "",
				"COYOTE_WORKSPACE_HELPER_CACHE_MAX_UPLOAD_SIZE_MB":   "",
				"WORKER_CACHE_STORAGE_ROOT":                          "",
				"CACHE_MAX_SIZE_MB":                                  "",
				"ARTIFACT_STORAGE_ROOT":                              "",
				"PUSH_EVENT_SECRET":                                  "",
				"GITHUB_WEBHOOK_SECRET":                              "",
				"AUTH_MODE":                                          "",
				"BOOTSTRAP_ADMIN_EMAILS":                             "",
				"AUTH_POST_LOGIN_REDIRECT_URL":                       "",
				"AUTH_POST_LOGOUT_REDIRECT_URL":                      "",
				"EMAIL_NOTIFICATIONS_ENABLED":                        "",
				"EMAIL_NOTIFICATION_RECIPIENTS":                      "",
				"SMTP_HOST":                                          "",
				"SMTP_PORT":                                          "",
				"SMTP_USERNAME":                                      "",
				"SMTP_PASSWORD":                                      "",
				"SMTP_FROM_ADDRESS":                                  "",
			},
			expected: Config{
				AppPort:                                "8080",
				DatabaseURLValue:                       "",
				DBHost:                                 "localhost",
				DBPort:                                 "5432",
				DBUser:                                 "coyote",
				DBPassword:                             "coyote",
				DBName:                                 "coyote_ci",
				DBSSLMode:                              "disable",
				DBMaxOpenConns:                         10,
				DBMaxIdleConns:                         5,
				DBConnMaxLifetime:                      30 * time.Minute,
				DBConnMaxIdleTime:                      5 * time.Minute,
				StepLeaseSeconds:                       45,
				WorkerStatusAddr:                       "",
				ExecutionBackend:                       "docker",
				ExecutionDefaultImage:                  "alpine:3.20",
				ExecutionWorkspaceRoot:                 defaultWorkspaceRoot,
				WorkerKubernetesNamespace:              "default",
				WorkerKubernetesMaxInFlightJobs:        1,
				WorkspaceHelperMaxUploadSizeMB:         1024,
				WorkspaceRevisionMaxUploadSizeMB:       2048,
				WorkspaceRevisionMaxUncompressedSizeMB: 4096,
				WorkspaceRevisionMaxArchiveEntries:     100000,
				WorkspaceHelperCacheMaxUploadSizeMB:    10240,
				CacheArchiveMaxUncompressedSizeMB:      4096,
				CacheArchiveMaxEntries:                 100000,
				WorkerCacheStorageRoot:                 defaultCacheRoot,
				WorkerCacheMaxSizeMB:                   10240,
				ArtifactStorageRoot:                    defaultArtifactRoot,
				ArtifactStorageProvider:                "filesystem",
				CloudBuildSourcePrefix:                 "coyote-sources",
				PushEventSecret:                        "",
				GitHubWebhookSecret:                    "",
				GitHubStatusToken:                      "",
				AuthMode:                               "disabled",
				OIDCScopes:                             "openid email profile",
				SessionCookieName:                      "coyote_session",
				SessionCookieSecure:                    true,
				SessionCookieSameSite:                  "lax",
				AuthPostLoginRedirectURL:               "",
				AuthPostLogoutRedirectURL:              "",
				EmailNotificationsEnabled:              true,
				EmailNotificationRecipients:            "dev@localhost",
				NotificationRecoveryInterval:           15 * time.Second,
				NotificationRecoveryBatchSize:          25,
				SCMStatusRecoveryInterval:              15 * time.Second,
				SCMStatusRecoveryBatchSize:             25,
				SMTPHost:                               "mailpit",
				SMTPPort:                               "1025",
				SMTPUsername:                           "",
				SMTPPassword:                           "",
				SMTPFromAddress:                        "coyote-ci@localhost",
			},
		},
		{
			name: "uses env values when set",
			env: map[string]string{
				"APP_PORT":                             "9999",
				"DATABASE_URL":                         "postgres://external/external?sslmode=require",
				"DB_HOST":                              "db.internal",
				"DB_PORT":                              "5433",
				"DB_USER":                              "user1",
				"DB_PASSWORD":                          "pass1",
				"DB_NAME":                              "name1",
				"DB_SSLMODE":                           "require",
				"DB_MAX_OPEN_CONNS":                    "25",
				"DB_MAX_IDLE_CONNS":                    "12",
				"DB_CONN_MAX_LIFETIME":                 "45m",
				"DB_CONN_MAX_IDLE_TIME":                "10m",
				"WORKER_STEP_LEASE_SECONDS":            "60",
				"WORKER_STATUS_ADDR":                   "127.0.0.1:9091",
				"WORKER_EXECUTION_BACKEND":             "inprocess",
				"WORKER_EXECUTION_DEFAULT_IMAGE":       "golang:1.23-alpine",
				"WORKER_EXECUTION_WORKSPACE_ROOT":      "/var/tmp/coyote-workspaces",
				"WORKER_KUBERNETES_NAMESPACE":          "coyote-system",
				"WORKER_KUBERNETES_KUBECONFIG":         "/tmp/kubeconfig",
				"WORKER_KUBERNETES_MAX_IN_FLIGHT_JOBS": "3",
				"COYOTE_WORKSPACE_REVISION_MAX_UPLOAD_SIZE_MB":       "3072",
				"COYOTE_WORKSPACE_REVISION_MAX_UNCOMPRESSED_SIZE_MB": "6144",
				"COYOTE_WORKSPACE_REVISION_MAX_ARCHIVE_ENTRIES":      "120000",
				"COYOTE_WORKSPACE_HELPER_CACHE_MAX_UPLOAD_SIZE_MB":   "3072",
				"WORKER_CACHE_STORAGE_ROOT":                          "/var/tmp/coyote-cache",
				"CACHE_MAX_SIZE_MB":                                  "2048",
				"ARTIFACT_STORAGE_ROOT":                              "/var/tmp/coyote-artifacts",
				"PUSH_EVENT_SECRET":                                  "push-secret",
				"GITHUB_WEBHOOK_SECRET":                              "github-secret",
				"AUTH_MODE":                                          "header",
				"BOOTSTRAP_ADMIN_EMAILS":                             "Admin@Example.com,ops@example.com",
				"OIDC_ISSUER_URL":                                    "https://issuer.example.com",
				"OIDC_CLIENT_ID":                                     "coyote",
				"OIDC_CLIENT_SECRET":                                 "secret",
				"OIDC_CLIENT_SECRET_FILE":                            "/run/secrets/coyote/oidc-client-secret",
				"OIDC_REDIRECT_URL":                                  "http://localhost:8080/auth/callback",
				"OIDC_SCOPES":                                        "openid email",
				"SESSION_SECRET":                                     "session-secret",
				"SESSION_SECRET_FILE":                                "/run/secrets/coyote/session-secret",
				"SESSION_COOKIE_NAME":                                "custom_session",
				"SESSION_COOKIE_SECURE":                              "false",
				"SESSION_COOKIE_SAME_SITE":                           "strict",
				"AUTH_POST_LOGIN_REDIRECT_URL":                       "http://localhost:3000/",
				"AUTH_POST_LOGOUT_REDIRECT_URL":                      "http://localhost:3000/",
				"EMAIL_NOTIFICATIONS_ENABLED":                        "false",
				"EMAIL_NOTIFICATION_RECIPIENTS":                      "dev1@example.com, dev2@example.com ",
				"SMTP_HOST":                                          "smtp.internal",
				"SMTP_PORT":                                          "2525",
				"SMTP_USERNAME":                                      "mailer",
				"SMTP_PASSWORD":                                      "secret",
				"SMTP_FROM_ADDRESS":                                  "coyote@example.com",
			},
			expected: Config{
				AppPort:                                "9999",
				DatabaseURLValue:                       "postgres://external/external?sslmode=require",
				DBHost:                                 "db.internal",
				DBPort:                                 "5433",
				DBUser:                                 "user1",
				DBPassword:                             "pass1",
				DBName:                                 "name1",
				DBSSLMode:                              "require",
				DBMaxOpenConns:                         25,
				DBMaxIdleConns:                         12,
				DBConnMaxLifetime:                      45 * time.Minute,
				DBConnMaxIdleTime:                      10 * time.Minute,
				StepLeaseSeconds:                       60,
				WorkerStatusAddr:                       "127.0.0.1:9091",
				ExecutionBackend:                       "inprocess",
				ExecutionDefaultImage:                  "golang:1.23-alpine",
				ExecutionWorkspaceRoot:                 "/var/tmp/coyote-workspaces",
				WorkerKubernetesNamespace:              "coyote-system",
				WorkerKubernetesKubeconfig:             "/tmp/kubeconfig",
				WorkerKubernetesMaxInFlightJobs:        3,
				WorkspaceHelperMaxUploadSizeMB:         1024,
				WorkspaceRevisionMaxUploadSizeMB:       3072,
				WorkspaceRevisionMaxUncompressedSizeMB: 6144,
				WorkspaceRevisionMaxArchiveEntries:     120000,
				WorkspaceHelperCacheMaxUploadSizeMB:    3072,
				WorkerCacheStorageRoot:                 "/var/tmp/coyote-cache",
				WorkerCacheMaxSizeMB:                   2048,
				ArtifactStorageRoot:                    "/var/tmp/coyote-artifacts",
				ArtifactStorageProvider:                "filesystem",
				PushEventSecret:                        "push-secret",
				GitHubWebhookSecret:                    "github-secret",
				GitHubStatusToken:                      "",
				AuthMode:                               "header",
				BootstrapAdminEmails:                   "Admin@Example.com,ops@example.com",
				OIDCIssuerURL:                          "https://issuer.example.com",
				OIDCClientID:                           "coyote",
				OIDCClientSecret:                       "secret",
				OIDCClientSecretFile:                   "/run/secrets/coyote/oidc-client-secret",
				OIDCRedirectURL:                        "http://localhost:8080/auth/callback",
				OIDCScopes:                             "openid email",
				SessionSecret:                          "session-secret",
				SessionSecretFile:                      "/run/secrets/coyote/session-secret",
				SessionCookieName:                      "custom_session",
				SessionCookieSecure:                    false,
				SessionCookieSameSite:                  "strict",
				AuthPostLoginRedirectURL:               "http://localhost:3000/",
				AuthPostLogoutRedirectURL:              "http://localhost:3000/",
				EmailNotificationsEnabled:              false,
				EmailNotificationRecipients:            "dev1@example.com, dev2@example.com ",
				NotificationRecoveryInterval:           15 * time.Second,
				NotificationRecoveryBatchSize:          25,
				SCMStatusRecoveryInterval:              15 * time.Second,
				SCMStatusRecoveryBatchSize:             25,
				SMTPHost:                               "smtp.internal",
				SMTPPort:                               "2525",
				SMTPUsername:                           "mailer",
				SMTPPassword:                           "secret",
				SMTPFromAddress:                        "coyote@example.com",
			},
		},
		{
			name: "invalid lease seconds falls back to default",
			env: map[string]string{
				"APP_PORT":                        "",
				"DATABASE_URL":                    "",
				"DB_HOST":                         "",
				"DB_PORT":                         "",
				"DB_USER":                         "",
				"DB_PASSWORD":                     "",
				"DB_NAME":                         "",
				"DB_SSLMODE":                      "",
				"DB_MAX_OPEN_CONNS":               "",
				"DB_MAX_IDLE_CONNS":               "",
				"DB_CONN_MAX_LIFETIME":            "",
				"DB_CONN_MAX_IDLE_TIME":           "",
				"WORKER_STEP_LEASE_SECONDS":       "not-an-int",
				"WORKER_STATUS_ADDR":              "",
				"WORKER_EXECUTION_BACKEND":        "",
				"WORKER_EXECUTION_DEFAULT_IMAGE":  "",
				"WORKER_EXECUTION_WORKSPACE_ROOT": "",
				"WORKER_CACHE_STORAGE_ROOT":       "",
				"CACHE_MAX_SIZE_MB":               "",
				"ARTIFACT_STORAGE_ROOT":           "",
				"PUSH_EVENT_SECRET":               "",
				"GITHUB_WEBHOOK_SECRET":           "",
				"AUTH_MODE":                       "",
				"BOOTSTRAP_ADMIN_EMAILS":          "",
				"AUTH_POST_LOGIN_REDIRECT_URL":    "",
				"AUTH_POST_LOGOUT_REDIRECT_URL":   "",
				"EMAIL_NOTIFICATIONS_ENABLED":     "",
				"EMAIL_NOTIFICATION_RECIPIENTS":   "",
				"SMTP_HOST":                       "",
				"SMTP_PORT":                       "",
				"SMTP_USERNAME":                   "",
				"SMTP_PASSWORD":                   "",
				"SMTP_FROM_ADDRESS":               "",
			},
			expected: Config{
				AppPort:                                "8080",
				DatabaseURLValue:                       "",
				DBHost:                                 "localhost",
				DBPort:                                 "5432",
				DBUser:                                 "coyote",
				DBPassword:                             "coyote",
				DBName:                                 "coyote_ci",
				DBSSLMode:                              "disable",
				DBMaxOpenConns:                         10,
				DBMaxIdleConns:                         5,
				DBConnMaxLifetime:                      30 * time.Minute,
				DBConnMaxIdleTime:                      5 * time.Minute,
				StepLeaseSeconds:                       45,
				WorkerStatusAddr:                       "",
				ExecutionBackend:                       "docker",
				ExecutionDefaultImage:                  "alpine:3.20",
				ExecutionWorkspaceRoot:                 defaultWorkspaceRoot,
				WorkerKubernetesNamespace:              "default",
				WorkspaceHelperMaxUploadSizeMB:         1024,
				WorkspaceRevisionMaxUploadSizeMB:       2048,
				WorkspaceRevisionMaxUncompressedSizeMB: 4096,
				WorkspaceRevisionMaxArchiveEntries:     100000,
				WorkspaceHelperCacheMaxUploadSizeMB:    10240,
				CacheArchiveMaxUncompressedSizeMB:      4096,
				CacheArchiveMaxEntries:                 100000,
				WorkerCacheStorageRoot:                 defaultCacheRoot,
				WorkerCacheMaxSizeMB:                   10240,
				ArtifactStorageRoot:                    defaultArtifactRoot,
				ArtifactStorageProvider:                "filesystem",
				PushEventSecret:                        "",
				GitHubWebhookSecret:                    "",
				GitHubStatusToken:                      "",
				AuthMode:                               "disabled",
				OIDCScopes:                             "openid email profile",
				SessionCookieName:                      "coyote_session",
				SessionCookieSecure:                    true,
				SessionCookieSameSite:                  "lax",
				AuthPostLoginRedirectURL:               "",
				AuthPostLogoutRedirectURL:              "",
				EmailNotificationsEnabled:              true,
				EmailNotificationRecipients:            "dev@localhost",
				NotificationRecoveryInterval:           15 * time.Second,
				NotificationRecoveryBatchSize:          25,
				SCMStatusRecoveryInterval:              15 * time.Second,
				SCMStatusRecoveryBatchSize:             25,
				SMTPHost:                               "mailpit",
				SMTPPort:                               "1025",
				SMTPUsername:                           "",
				SMTPPassword:                           "",
				SMTPFromAddress:                        "coyote-ci@localhost",
			},
		},
		{
			name: "invalid duration falls back to default",
			env: map[string]string{
				"DB_CONN_MAX_LIFETIME":          "invalid",
				"DB_CONN_MAX_IDLE_TIME":         "still-invalid",
				"WORKER_CACHE_STORAGE_ROOT":     "",
				"PUSH_EVENT_SECRET":             "",
				"GITHUB_WEBHOOK_SECRET":         "",
				"AUTH_MODE":                     "",
				"BOOTSTRAP_ADMIN_EMAILS":        "",
				"AUTH_POST_LOGIN_REDIRECT_URL":  "",
				"AUTH_POST_LOGOUT_REDIRECT_URL": "",
				"EMAIL_NOTIFICATIONS_ENABLED":   "not-a-bool",
				"EMAIL_NOTIFICATION_RECIPIENTS": "",
				"SMTP_HOST":                     "",
				"SMTP_PORT":                     "",
				"SMTP_USERNAME":                 "",
				"SMTP_PASSWORD":                 "",
				"SMTP_FROM_ADDRESS":             "",
			},
			expected: Config{
				AppPort:                                "8080",
				DatabaseURLValue:                       "",
				DBHost:                                 "localhost",
				DBPort:                                 "5432",
				DBUser:                                 "coyote",
				DBPassword:                             "coyote",
				DBName:                                 "coyote_ci",
				DBSSLMode:                              "disable",
				DBMaxOpenConns:                         10,
				DBMaxIdleConns:                         5,
				DBConnMaxLifetime:                      30 * time.Minute,
				DBConnMaxIdleTime:                      5 * time.Minute,
				StepLeaseSeconds:                       45,
				WorkerStatusAddr:                       "",
				ExecutionBackend:                       "docker",
				ExecutionDefaultImage:                  "alpine:3.20",
				ExecutionWorkspaceRoot:                 defaultWorkspaceRoot,
				WorkerKubernetesNamespace:              "default",
				WorkspaceHelperMaxUploadSizeMB:         1024,
				WorkspaceRevisionMaxUploadSizeMB:       2048,
				WorkspaceRevisionMaxUncompressedSizeMB: 4096,
				WorkspaceRevisionMaxArchiveEntries:     100000,
				WorkspaceHelperCacheMaxUploadSizeMB:    10240,
				WorkerCacheStorageRoot:                 defaultCacheRoot,
				WorkerCacheMaxSizeMB:                   10240,
				ArtifactStorageRoot:                    defaultArtifactRoot,
				ArtifactStorageProvider:                "filesystem",
				PushEventSecret:                        "",
				GitHubWebhookSecret:                    "",
				GitHubStatusToken:                      "",
				AuthMode:                               "disabled",
				OIDCScopes:                             "openid email profile",
				SessionCookieName:                      "coyote_session",
				SessionCookieSecure:                    true,
				SessionCookieSameSite:                  "lax",
				EmailNotificationsEnabled:              true,
				EmailNotificationRecipients:            "dev@localhost",
				NotificationRecoveryInterval:           15 * time.Second,
				NotificationRecoveryBatchSize:          25,
				SCMStatusRecoveryInterval:              15 * time.Second,
				SCMStatusRecoveryBatchSize:             25,
				SMTPHost:                               "mailpit",
				SMTPPort:                               "1025",
				SMTPUsername:                           "",
				SMTPPassword:                           "",
				SMTPFromAddress:                        "coyote-ci@localhost",
			},
		},
	}

	managedEnvKeys := []string{
		"APP_BASE_URL",
		"APP_PORT",
		"ARTIFACT_GCS_BUCKET",
		"ARTIFACT_GCS_PREFIX",
		"ARTIFACT_GCS_PROJECT",
		"ARTIFACT_STORAGE_PROVIDER",
		"ARTIFACT_STORAGE_ROOT",
		"ARTIFACT_STORAGE_STRICT",
		"AUTH_MODE",
		"AUTH_POST_LOGIN_REDIRECT_URL",
		"AUTH_POST_LOGOUT_REDIRECT_URL",
		"BOOTSTRAP_ADMIN_EMAILS",
		"CACHE_MAX_SIZE_MB",
		"CLOUD_BUILD_ARTIFACT_REGISTRY_REPOSITORY",
		"CLOUD_BUILD_LOCATION",
		"CLOUD_BUILD_PROJECT",
		"CLOUD_BUILD_RUNTIME_SERVICE_ACCOUNT",
		"CLOUD_BUILD_SOURCE_BUCKET",
		"CLOUD_BUILD_SOURCE_PREFIX",
		"COYOTE_KUBERNETES_ARTIFACT_HELPER_ENABLED",
		"COYOTE_KUBERNETES_CACHE_HELPER_ENABLED",
		"COYOTE_PUBLIC_URL",
		"COYOTE_WORKSPACE_HELPER_CACHE_MAX_ARCHIVE_ENTRIES",
		"COYOTE_WORKSPACE_HELPER_CACHE_MAX_UNCOMPRESSED_SIZE_MB",
		"COYOTE_WORKSPACE_HELPER_CACHE_MAX_UPLOAD_SIZE_MB",
		"COYOTE_WORKSPACE_HELPER_CAPABILITY_SECRET",
		"COYOTE_WORKSPACE_HELPER_CAPABILITY_SECRET_FILE",
		"COYOTE_WORKSPACE_HELPER_ENABLED",
		"COYOTE_WORKSPACE_HELPER_KUBECONFIG",
		"COYOTE_WORKSPACE_HELPER_MAX_ARCHIVE_ENTRIES",
		"COYOTE_WORKSPACE_HELPER_MAX_UPLOAD_SIZE_MB",
		"COYOTE_WORKSPACE_HELPER_MAX_UNCOMPRESSED_SIZE_MB",
		"COYOTE_WORKSPACE_HELPER_SERVICE_ACCOUNT",
		"COYOTE_WORKSPACE_REVISION_MAX_ARCHIVE_ENTRIES",
		"COYOTE_WORKSPACE_REVISION_MAX_UNCOMPRESSED_SIZE_MB",
		"COYOTE_WORKSPACE_REVISION_MAX_UPLOAD_SIZE_MB",
		"COYOTE_WORKSPACE_REVISION_STORAGE_ROOT",
		"DATABASE_URL",
		"DATABASE_URL_FILE",
		"DB_CONN_MAX_IDLE_TIME",
		"DB_CONN_MAX_LIFETIME",
		"DB_HOST",
		"DB_MAX_IDLE_CONNS",
		"DB_MAX_OPEN_CONNS",
		"DB_NAME",
		"DB_PASSWORD",
		"DB_PORT",
		"DB_SSLMODE",
		"DB_USER",
		"EMAIL_NOTIFICATIONS_ENABLED",
		"EMAIL_NOTIFICATION_RECIPIENTS",
		"GITHUB_STATUS_TOKEN",
		"GITHUB_WEBHOOK_SECRET",
		"GOOGLE_CLOUD_PROJECT",
		"KUBECONFIG",
		"NOTIFICATION_RECOVERY_BATCH_SIZE",
		"NOTIFICATION_RECOVERY_INTERVAL",
		"OIDC_CLIENT_ID",
		"OIDC_CLIENT_SECRET",
		"OIDC_CLIENT_SECRET_FILE",
		"OIDC_ISSUER_URL",
		"OIDC_REDIRECT_URL",
		"OIDC_SCOPES",
		"PUSH_EVENT_SECRET",
		"SCM_STATUS_RECOVERY_BATCH_SIZE",
		"SCM_STATUS_RECOVERY_INTERVAL",
		"SESSION_COOKIE_NAME",
		"SESSION_COOKIE_SAME_SITE",
		"SESSION_COOKIE_SECURE",
		"SESSION_SECRET",
		"SESSION_SECRET_FILE",
		"SMTP_FROM_ADDRESS",
		"SMTP_HOST",
		"SMTP_PASSWORD",
		"SMTP_PORT",
		"SMTP_USERNAME",
		"WORKER_CACHE_GCS_BUCKET",
		"WORKER_CACHE_GCS_PREFIX",
		"WORKER_CACHE_GCS_PROJECT",
		"WORKER_CACHE_STORAGE_PROVIDER",
		"WORKER_KUBERNETES_NAMESPACE",
		"WORKER_KUBERNETES_KUBECONFIG",
		"WORKER_KUBERNETES_MAX_IN_FLIGHT_JOBS",
		"WORKER_KUBERNETES_TEST_STEP_NODES",
		"WORKER_CACHE_STORAGE_ROOT",
		"WORKER_CACHE_STORAGE_STRICT",
		"WORKER_EXECUTION_BACKEND",
		"WORKER_EXECUTION_DEFAULT_IMAGE",
		"WORKER_EXECUTION_WORKSPACE_ROOT",
		"WORKER_KUBERNETES_HELPER_IMAGE",
		"WORKER_KUBERNETES_INTERNAL_API_URL",
		"WORKER_MOUNT_DOCKER_SOCKET",
		"WORKER_STATUS_ADDR",
		"WORKER_STEP_LEASE_SECONDS",
		"WORKSPACE_REVISION_GCS_BUCKET",
		"WORKSPACE_REVISION_GCS_PREFIX",
		"WORKSPACE_REVISION_STORAGE_PROVIDER",
		"WORKSPACE_REVISION_STORAGE_STRICT",
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range managedEnvKeys {
				t.Setenv(key, "")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			got := Load()
			expected := tc.expected
			if expected.WorkerKubernetesMaxInFlightJobs == 0 {
				expected.WorkerKubernetesMaxInFlightJobs = 1
			}
			expected.WorkspaceHelperServiceAccount = "coyote-workspace-helper"
			expected.CacheArchiveMaxUncompressedSizeMB = 4096
			expected.CacheArchiveMaxEntries = 100000
			if expected.CloudBuildSourcePrefix == "" {
				expected.CloudBuildSourcePrefix = "coyote-sources"
			}
			if got != expected {
				t.Fatalf("expected %+v, got %+v", expected, got)
			}
		})
	}
}

func TestGetEnvPositiveInt(t *testing.T) {
	t.Setenv("COYOTE_TEST_POSITIVE_INT", "0")
	if value := getEnvPositiveInt("COYOTE_TEST_POSITIVE_INT", 1); value != 1 {
		t.Fatalf("zero value=%d, want 1", value)
	}
	t.Setenv("COYOTE_TEST_POSITIVE_INT", "-2")
	if value := getEnvPositiveInt("COYOTE_TEST_POSITIVE_INT", 1); value != 1 {
		t.Fatalf("negative value=%d, want 1", value)
	}
	t.Setenv("COYOTE_TEST_POSITIVE_INT", "4")
	if value := getEnvPositiveInt("COYOTE_TEST_POSITIVE_INT", 1); value != 4 {
		t.Fatalf("positive value=%d, want 4", value)
	}
}

func TestLoadCloudBuildMachineType(t *testing.T) {
	t.Setenv("CLOUD_BUILD_PROJECT", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	for _, value := range []string{"", "E2_HIGHCPU_8"} {
		t.Setenv("CLOUD_BUILD_MACHINE_TYPE", value)
		cfg := Load()
		if cfg.CloudBuildMachineType != value || cfg.CloudBuildProject != "" {
			t.Fatalf("machine type=%q project=%q, want %q without enabling Cloud Build", cfg.CloudBuildMachineType, cfg.CloudBuildProject, value)
		}
	}
}

func TestLoadCloudBuildProjectFallsBackToGoogleCloudProject(t *testing.T) {
	t.Setenv("CLOUD_BUILD_PROJECT", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "gke-project")
	if cfg := Load(); cfg.CloudBuildProject != "gke-project" {
		t.Fatalf("cloud build project=%q", cfg.CloudBuildProject)
	}

	t.Setenv("CLOUD_BUILD_PROJECT", "configured-project")
	if cfg := Load(); cfg.CloudBuildProject != "configured-project" {
		t.Fatalf("cloud build project=%q", cfg.CloudBuildProject)
	}
}

func TestLoadWorkspaceHelperCapabilityConfig(t *testing.T) {
	t.Setenv("COYOTE_WORKSPACE_HELPER_ENABLED", "true")
	t.Setenv("COYOTE_WORKSPACE_HELPER_KUBECONFIG", "/server/kubeconfig")
	t.Setenv("COYOTE_WORKSPACE_HELPER_SERVICE_ACCOUNT", "workspace-helper")
	t.Setenv("COYOTE_WORKSPACE_HELPER_CAPABILITY_SECRET", "workspace-helper-signing-secret")
	t.Setenv("COYOTE_WORKSPACE_HELPER_CACHE_MAX_UNCOMPRESSED_SIZE_MB", "2048")
	t.Setenv("COYOTE_WORKSPACE_HELPER_CACHE_MAX_ARCHIVE_ENTRIES", "20000")

	cfg := Load()
	if !cfg.WorkspaceHelperCapabilityEnabled {
		t.Fatal("expected workspace helper capability exchange to be enabled")
	}

	if cfg.WorkspaceHelperKubeconfig != "/server/kubeconfig" {
		t.Fatalf("kubeconfig=%q", cfg.WorkspaceHelperKubeconfig)
	}
	if cfg.WorkspaceHelperServiceAccount != "workspace-helper" {
		t.Fatalf("service account=%q", cfg.WorkspaceHelperServiceAccount)
	}
	if cfg.WorkspaceHelperCapabilitySecret != "workspace-helper-signing-secret" {
		t.Fatalf("capability secret was not loaded")
	}
	if cfg.CacheArchiveMaxUncompressedSizeMB != 2048 || cfg.CacheArchiveMaxEntries != 20000 {
		t.Fatalf("cache limits=%d MiB/%d entries", cfg.CacheArchiveMaxUncompressedSizeMB, cfg.CacheArchiveMaxEntries)
	}
}

func TestWorkspaceHelperCapabilitySecretValuePrefersFile(t *testing.T) {
	secretFile := filepath.Join(t.TempDir(), "workspace-helper-secret")
	if writeErr := os.WriteFile(secretFile, []byte("file-secret\n"), 0o600); writeErr != nil {
		t.Fatalf("write secret file: %v", writeErr)
	}

	cfg := Config{
		WorkspaceHelperCapabilitySecret:     "environment-secret",
		WorkspaceHelperCapabilitySecretFile: secretFile,
	}
	secret, secretErr := cfg.WorkspaceHelperCapabilitySecretValue()
	if secretErr != nil || secret != "file-secret" {
		t.Fatalf("secret=%q err=%v", secret, secretErr)
	}

	if _, missingErr := (Config{WorkspaceHelperCapabilitySecretFile: filepath.Join(t.TempDir(), "missing")}).WorkspaceHelperCapabilitySecretValue(); missingErr == nil {
		t.Fatal("expected unreadable secret file error")
	}

	secret, secretErr = (Config{WorkspaceHelperCapabilitySecret: "environment-secret"}).WorkspaceHelperCapabilitySecretValue()
	if secretErr != nil || secret != "environment-secret" {
		t.Fatalf("environment secret=%q err=%v", secret, secretErr)
	}
}

func TestOIDCAndSessionSecretValuesPreferFiles(t *testing.T) {
	oidcSecretFile := filepath.Join(t.TempDir(), "oidc-client-secret")
	if writeErr := os.WriteFile(oidcSecretFile, []byte("oidc-file-secret\n"), 0o600); writeErr != nil {
		t.Fatalf("write OIDC secret file: %v", writeErr)
	}
	sessionSecretFile := filepath.Join(t.TempDir(), "session-secret")
	if writeErr := os.WriteFile(sessionSecretFile, []byte("session-file-secret\n"), 0o600); writeErr != nil {
		t.Fatalf("write session secret file: %v", writeErr)
	}

	cfg := Config{
		OIDCClientSecret:     "environment-oidc-secret",
		OIDCClientSecretFile: oidcSecretFile,
		SessionSecret:        "environment-session-secret",
		SessionSecretFile:    sessionSecretFile,
	}
	oidcSecret, oidcSecretErr := cfg.OIDCClientSecretValue()
	if oidcSecretErr != nil || oidcSecret != "oidc-file-secret" {
		t.Fatalf("OIDC secret=%q err=%v", oidcSecret, oidcSecretErr)
	}
	sessionSecret, sessionSecretErr := cfg.SessionSecretValue()
	if sessionSecretErr != nil || sessionSecret != "session-file-secret" {
		t.Fatalf("session secret=%q err=%v", sessionSecret, sessionSecretErr)
	}

	if _, missingErr := (Config{OIDCClientSecretFile: filepath.Join(t.TempDir(), "missing")}).OIDCClientSecretValue(); missingErr == nil {
		t.Fatal("expected unreadable OIDC secret file error")
	}
	if _, missingErr := (Config{SessionSecretFile: filepath.Join(t.TempDir(), "missing")}).SessionSecretValue(); missingErr == nil {
		t.Fatal("expected unreadable session secret file error")
	}

	oidcSecret, oidcSecretErr = (Config{OIDCClientSecret: "environment-oidc-secret"}).OIDCClientSecretValue()
	if oidcSecretErr != nil || oidcSecret != "environment-oidc-secret" {
		t.Fatalf("environment OIDC secret=%q err=%v", oidcSecret, oidcSecretErr)
	}
	sessionSecret, sessionSecretErr = (Config{SessionSecret: "environment-session-secret"}).SessionSecretValue()
	if sessionSecretErr != nil || sessionSecret != "environment-session-secret" {
		t.Fatalf("environment session secret=%q err=%v", sessionSecret, sessionSecretErr)
	}
}

func TestLoadWorkspaceRevisionLimitsFallBackToLegacySettings(t *testing.T) {
	t.Setenv("COYOTE_WORKSPACE_HELPER_MAX_UNCOMPRESSED_SIZE_MB", "2048")
	t.Setenv("COYOTE_WORKSPACE_HELPER_MAX_ARCHIVE_ENTRIES", "20000")
	if cfg := Load(); cfg.WorkspaceRevisionMaxUncompressedSizeMB != 2048 || cfg.WorkspaceRevisionMaxArchiveEntries != 20000 {
		t.Fatalf("revision limits=%d MiB/%d entries", cfg.WorkspaceRevisionMaxUncompressedSizeMB, cfg.WorkspaceRevisionMaxArchiveEntries)
	}

	t.Setenv("COYOTE_WORKSPACE_REVISION_MAX_UNCOMPRESSED_SIZE_MB", "3072")
	t.Setenv("COYOTE_WORKSPACE_REVISION_MAX_ARCHIVE_ENTRIES", "30000")
	if cfg := Load(); cfg.WorkspaceRevisionMaxUncompressedSizeMB != 3072 || cfg.WorkspaceRevisionMaxArchiveEntries != 30000 {
		t.Fatalf("revision limits=%d MiB/%d entries", cfg.WorkspaceRevisionMaxUncompressedSizeMB, cfg.WorkspaceRevisionMaxArchiveEntries)
	}
}

func TestLoadWorkspaceRevisionStorageRoot(t *testing.T) {
	t.Setenv("COYOTE_WORKSPACE_REVISION_STORAGE_ROOT", "/var/lib/coyote-workspace-revisions")

	if cfg := Load(); cfg.WorkspaceRevisionStorageRoot != "/var/lib/coyote-workspace-revisions" {
		t.Fatalf("workspace revision storage root=%q", cfg.WorkspaceRevisionStorageRoot)
	}
}

func TestNormalizePublicURL(t *testing.T) {
	if got := normalizePublicURL(" https://ci.example.com/ "); got != "https://ci.example.com" {
		t.Fatalf("expected trimmed public url, got %q", got)
	}
	if got := normalizePublicURL(""); got != "" {
		t.Fatalf("expected empty public url, got %q", got)
	}
}

func TestConfig_DatabaseURL(t *testing.T) {
	tests := []struct {
		name     string
		cfg      Config
		expected string
	}{
		{
			name: "returns explicit database url when provided",
			cfg: Config{
				DatabaseURLValue: "postgres://example/overridden?sslmode=require",
				DBUser:           "ignored",
				DBPassword:       "ignored",
				DBHost:           "ignored",
				DBPort:           "5432",
				DBName:           "ignored",
				DBSSLMode:        "disable",
			},
			expected: "postgres://example/overridden?sslmode=require",
		},
		{
			name: "builds url from config fields",
			cfg: Config{
				DBUser:     "user",
				DBPassword: "pass",
				DBHost:     "localhost",
				DBPort:     "5432",
				DBName:     "db",
				DBSSLMode:  "disable",
			},
			expected: "postgres://user:pass@localhost:5432/db?sslmode=disable",
		},
		{
			name: "ignores whitespace-only explicit database url",
			cfg: Config{
				DatabaseURLValue: "   \t\n  ",
				DBUser:           "user",
				DBPassword:       "pass",
				DBHost:           "localhost",
				DBPort:           "5432",
				DBName:           "db",
				DBSSLMode:        "disable",
			},
			expected: "postgres://user:pass@localhost:5432/db?sslmode=disable",
		},
		{
			name: "keeps provided ssl mode",
			cfg: Config{
				DBUser:     "u",
				DBPassword: "p",
				DBHost:     "h",
				DBPort:     "1",
				DBName:     "n",
				DBSSLMode:  "require",
			},
			expected: "postgres://u:p@h:1/n?sslmode=require",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, databaseURLErr := tc.cfg.DatabaseURL()
			if databaseURLErr != nil {
				t.Fatalf("database url: %v", databaseURLErr)
			}
			if got != tc.expected {
				t.Fatalf("expected %q, got %q", tc.expected, got)
			}
		})
	}
}

func TestConfig_UsesDatabaseURL(t *testing.T) {
	cfg := Config{
		DatabaseURLValue: "postgres://example/db?sslmode=require",
	}
	if !cfg.UsesDatabaseURL() {
		t.Fatalf("expected UsesDatabaseURL to return true")
	}

	cfg.DatabaseURLValue = "   "
	if cfg.UsesDatabaseURL() {
		t.Fatalf("expected UsesDatabaseURL to return false for whitespace-only value")
	}
}

func TestConfig_DatabaseConfigMode(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{name: "file", cfg: Config{DatabaseURLFile: "/var/run/secrets/coyote/database-url"}, want: "DATABASE_URL_FILE"},
		{name: "environment", cfg: Config{DatabaseURLValue: "postgres://example/coyote"}, want: "DATABASE_URL"},
		{name: "split fields", cfg: Config{}, want: "discrete DB_* settings"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.cfg.DatabaseConfigMode(); got != testCase.want {
				t.Fatalf("database config mode=%q, want %q", got, testCase.want)
			}
		})
	}
}

func TestLoad_DatabaseURLPrecedenceOverSplitFields(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://external-user:external-pass@external-host:5432/external-db?sslmode=require")
	t.Setenv("DB_HOST", "local-host")
	t.Setenv("DB_PORT", "5433")
	t.Setenv("DB_USER", "local-user")
	t.Setenv("DB_PASSWORD", "local-pass")
	t.Setenv("DB_NAME", "local-db")
	t.Setenv("DB_SSLMODE", "disable")

	cfg := Load()
	got, databaseURLErr := cfg.DatabaseURL()
	if databaseURLErr != nil {
		t.Fatalf("database url: %v", databaseURLErr)
	}
	expected := "postgres://external-user:external-pass@external-host:5432/external-db?sslmode=require"
	if got != expected {
		t.Fatalf("expected DATABASE_URL to take precedence, got %q", got)
	}
	if !cfg.UsesDatabaseURL() {
		t.Fatalf("expected UsesDatabaseURL to return true when DATABASE_URL is set")
	}
}

func TestLoad_DatabaseURLFilePrecedence(t *testing.T) {
	urlFile := filepath.Join(t.TempDir(), "database-url")
	if writeErr := os.WriteFile(urlFile, []byte("postgres://file-user:file-pass@127.0.0.1:5432/coyote_ci?sslmode=disable\n"), 0o600); writeErr != nil {
		t.Fatalf("write database URL file: %v", writeErr)
	}
	t.Setenv("DATABASE_URL_FILE", urlFile)
	t.Setenv("DATABASE_URL", "postgres://environment/ignored")

	cfg := Load()
	if cfg.DatabaseURLFile != urlFile {
		t.Fatalf("DATABASE_URL_FILE=%q, want %q", cfg.DatabaseURLFile, urlFile)
	}
	got, databaseURLErr := cfg.DatabaseURL()
	if databaseURLErr != nil {
		t.Fatalf("database url: %v", databaseURLErr)
	}
	if want := "postgres://file-user:file-pass@127.0.0.1:5432/coyote_ci?sslmode=disable"; got != want {
		t.Fatalf("database URL=%q, want %q", got, want)
	}
}

func TestConfig_DatabaseURLFile(t *testing.T) {
	urlFile := filepath.Join(t.TempDir(), "database-url")
	if writeErr := os.WriteFile(urlFile, []byte("  postgres://file-user:file-pass@127.0.0.1:5432/coyote_ci?sslmode=disable\n"), 0o600); writeErr != nil {
		t.Fatalf("write database URL file: %v", writeErr)
	}

	cfg := Config{DatabaseURLFile: urlFile, DatabaseURLValue: "postgres://environment/ignored"}
	got, databaseURLErr := cfg.DatabaseURL()
	if databaseURLErr != nil {
		t.Fatalf("database url: %v", databaseURLErr)
	}
	if want := "postgres://file-user:file-pass@127.0.0.1:5432/coyote_ci?sslmode=disable"; got != want {
		t.Fatalf("database URL=%q, want %q", got, want)
	}
	if gotMode := cfg.DatabaseConfigMode(); gotMode != "DATABASE_URL_FILE" {
		t.Fatalf("database config mode=%q", gotMode)
	}
}

func TestConfig_DatabaseURLFileErrorsDoNotFallBack(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		wantErr  string
	}{
		{name: "missing file", wantErr: "read DATABASE_URL_FILE"},
		{name: "empty file", contents: " \n\t ", wantErr: "is empty"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "database-url")
			if testCase.name != "missing file" {
				if writeErr := os.WriteFile(path, []byte(testCase.contents), 0o600); writeErr != nil {
					t.Fatalf("write database URL file: %v", writeErr)
				}
			}
			cfg := Config{DatabaseURLFile: path, DatabaseURLValue: "postgres://environment/must-not-be-used"}
			got, databaseURLErr := cfg.DatabaseURL()
			if databaseURLErr == nil || !strings.Contains(databaseURLErr.Error(), testCase.wantErr) {
				t.Fatalf("database URL error=%v, want containing %q", databaseURLErr, testCase.wantErr)
			}
			if got != "" {
				t.Fatalf("database URL=%q, want empty on error", got)
			}
		})
	}
}
