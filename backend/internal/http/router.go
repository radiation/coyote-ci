package http

import (
	"crypto/subtle"
	"encoding/json"
	nethttp "net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/radiation/coyote-ci/backend/internal/api"
	"github.com/radiation/coyote-ci/backend/internal/http/handler"
)

// maxRequestBodySize is the default limit applied to POST/PUT/PATCH request
// bodies. Requests exceeding this size receive 413 Request Entity Too Large.
const maxRequestBodySize = 1 << 20 // 1 MiB

type routerConfig struct {
	authMiddleware            func(nethttp.Handler) nethttp.Handler
	authHandler               *handler.AuthHandler
	notificationHandler       *handler.NotificationHandler
	userHandler               *handler.UserHandler
	serverInfoHandler         *handler.ServerInfoHandler
	apiTokenHandler           *handler.APITokenHandler
	projectMembershipHandler  *handler.ProjectMembershipHandler
	workerHandler             *handler.WorkerHandler
	workspaceHelperHandler    *handler.WorkspaceHelperHandler
	scmHandler                *handler.SCMHandler
	publicHandler             *handler.PublicHandler
	applicationReleaseHandler *handler.ApplicationReleaseHandler
}

func WithApplicationReleaseHandler(applicationReleaseHandler *handler.ApplicationReleaseHandler) RouterOption {
	return func(cfg *routerConfig) { cfg.applicationReleaseHandler = applicationReleaseHandler }
}

type RouterOption func(*routerConfig)

func WithAuthMiddleware(middleware func(nethttp.Handler) nethttp.Handler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.authMiddleware = middleware
	}
}

func WithUserHandler(userHandler *handler.UserHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.userHandler = userHandler
	}
}

func WithNotificationHandler(notificationHandler *handler.NotificationHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.notificationHandler = notificationHandler
	}
}

func WithServerInfoHandler(serverInfoHandler *handler.ServerInfoHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.serverInfoHandler = serverInfoHandler
	}
}

func WithAPITokenHandler(apiTokenHandler *handler.APITokenHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.apiTokenHandler = apiTokenHandler
	}
}

func WithAuthHandler(authHandler *handler.AuthHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.authHandler = authHandler
	}
}

func WithProjectMembershipHandler(projectMembershipHandler *handler.ProjectMembershipHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.projectMembershipHandler = projectMembershipHandler
	}
}

func WithWorkerHandler(workerHandler *handler.WorkerHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.workerHandler = workerHandler
	}
}

func WithWorkspaceHelperHandler(workspaceHelperHandler *handler.WorkspaceHelperHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.workspaceHelperHandler = workspaceHelperHandler
	}
}

func WithSCMHandler(scmHandler *handler.SCMHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.scmHandler = scmHandler
	}
}

func WithPublicHandler(publicHandler *handler.PublicHandler) RouterOption {
	return func(cfg *routerConfig) {
		cfg.publicHandler = publicHandler
	}
}

func NewRouter(buildHandler *handler.BuildHandler, artifactHandler *handler.ArtifactHandler, jobHandler *handler.JobHandler, projectHandler *handler.ProjectHandler, versionTagHandler *handler.VersionTagHandler, credentialHandler *handler.SourceCredentialHandler, eventHandler *handler.EventHandler, pushEventSecret string, options ...RouterOption) nethttp.Handler {
	cfg := routerConfig{}
	for _, option := range options {
		option(&cfg)
	}

	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(limitRequestBody(maxRequestBodySize))

	// Keep bare health endpoints for simple infra probes.
	r.Get("/health", handler.Health)
	r.Get("/healthz", handler.Health)
	if cfg.authHandler != nil {
		r.Get("/auth/login", cfg.authHandler.Login)
		r.Get("/auth/callback", cfg.authHandler.Callback)
		r.Post("/auth/logout", cfg.authHandler.Logout)
	}

	r.Route("/api", func(r chi.Router) {
		r.Get("/health", handler.Health)
		r.Get("/healthz", handler.Health)
		if cfg.serverInfoHandler != nil {
			r.Group(func(r chi.Router) {
				if cfg.authMiddleware != nil {
					r.Use(cfg.authMiddleware)
				}
				r.Get("/info", cfg.serverInfoHandler.GetInfo)
			})
		}
		if cfg.userHandler != nil {
			r.Get("/auth/config", cfg.userHandler.GetAuthConfig)
		}
		if cfg.notificationHandler != nil {
			if cfg.notificationHandler.HasSampleSender() {
				r.Post("/dev/notifications/sample-build", cfg.notificationHandler.SendSampleBuildFailure)
			}
		}
		if cfg.publicHandler != nil {
			r.Route("/public", func(r chi.Router) {
				r.Get("/projects", cfg.publicHandler.ListProjects)
				r.Get("/projects/{slug}", cfg.publicHandler.GetProject)
				r.Get("/projects/{slug}/builds", cfg.publicHandler.ListProjectBuilds)
				r.Get("/projects/{slug}/builds/{buildID}", cfg.publicHandler.GetProjectBuild)
			})
		}
		if cfg.workspaceHelperHandler != nil {
			r.Post("/internal/workspace-helper/capabilities", cfg.workspaceHelperHandler.ExchangeCapability)
			r.Post("/internal/workspace-helper/prepare", cfg.workspaceHelperHandler.PrepareWorkspace)
			r.Post("/internal/workspace-helper/publish", cfg.workspaceHelperHandler.PublishWorkspace)
			r.Post("/internal/workspace-helper/cache/restore", cfg.workspaceHelperHandler.RestoreCache)
			r.Post("/internal/workspace-helper/cache/publish-claim", cfg.workspaceHelperHandler.ClaimCachePublish)
			r.Post("/internal/workspace-helper/cache/publish-claim/release", cfg.workspaceHelperHandler.ReleaseCachePublishClaim)
			r.Post("/internal/workspace-helper/cache/save", cfg.workspaceHelperHandler.SaveCache)
			r.Post("/internal/workspace-helper/artifacts/plan", cfg.workspaceHelperHandler.PlanArtifacts)
			r.Post("/internal/workspace-helper/artifacts/upload", cfg.workspaceHelperHandler.UploadArtifact)
		}

		r.Route("/events", func(r chi.Router) {
			r.Use(requireSecret(pushEventSecret))
			r.Post("/push", eventHandler.IngestPushEvent)
		})

		r.Route("/webhooks", func(r chi.Router) {
			r.Post("/github/apps/{registrationID}", eventHandler.IngestGitHubWebhook)
		})

		r.Group(func(r chi.Router) {
			if cfg.authMiddleware != nil {
				r.Use(cfg.authMiddleware)
			}

			r.Get("/queue", buildHandler.ListQueue)
			if cfg.workerHandler != nil {
				r.Get("/workers", cfg.workerHandler.ListWorkers)
			}

			if cfg.userHandler != nil {
				r.Get("/me", cfg.userHandler.GetMe)
				if cfg.apiTokenHandler != nil {
					r.Get("/me/tokens", cfg.apiTokenHandler.ListMyTokens)
					r.Post("/me/tokens", cfg.apiTokenHandler.CreateMyToken)
					r.Delete("/me/tokens/{token_id}", cfg.apiTokenHandler.RevokeMyToken)
				}
				r.Route("/users", func(r chi.Router) {
					r.Get("/", cfg.userHandler.ListUsers)
					r.Post("/", cfg.userHandler.CreateUser)
					r.Get("/{id}", cfg.userHandler.GetUser)
					r.Patch("/{id}", cfg.userHandler.UpdateUser)
					r.Delete("/{id}", cfg.userHandler.DeleteUser)
				})
			}

			if cfg.notificationHandler != nil {
				r.Get("/me/slack-identity", cfg.notificationHandler.GetMySlackIdentity)
				r.Post("/me/slack-identity/resolve", cfg.notificationHandler.ResolveMySlackIdentity)
				r.Post("/me/slack-identity", cfg.notificationHandler.CreateMySlackIdentity)
				r.Patch("/me/slack-identity", cfg.notificationHandler.PatchMySlackIdentity)
				r.Delete("/me/slack-identity", cfg.notificationHandler.DeleteMySlackIdentity)
				r.Get("/me/notification-targets/email", cfg.notificationHandler.GetMyEmailTarget)
				r.Post("/me/notification-targets/email", cfg.notificationHandler.EnsureMyEmailTarget)
				r.Put("/me/notification-targets/email", cfg.notificationHandler.SetMyEmailTarget)
				r.Get("/me/notification-preferences/commit-author-failures", cfg.notificationHandler.GetMyCommitAuthorFailureNotificationPreference)
				r.Put("/me/notification-preferences/commit-author-failures", cfg.notificationHandler.SetMyCommitAuthorFailureNotificationPreference)
				r.Get("/me/notification-preferences/commit-author-successes", cfg.notificationHandler.GetMyCommitAuthorSuccessNotificationPreference)
				r.Put("/me/notification-preferences/commit-author-successes", cfg.notificationHandler.SetMyCommitAuthorSuccessNotificationPreference)
				r.Get("/settings/notifications/defaults", cfg.notificationHandler.GetNotificationDefaults)
				r.Put("/settings/notifications/defaults", cfg.notificationHandler.SetNotificationDefaults)
				r.Get("/settings/integrations/slack", cfg.notificationHandler.GetSlackWorkspaceIntegration)
				r.Put("/settings/integrations/slack", cfg.notificationHandler.PutSlackWorkspaceIntegration)
				r.Patch("/settings/integrations/slack", cfg.notificationHandler.PatchSlackWorkspaceIntegration)
				r.Delete("/settings/integrations/slack", cfg.notificationHandler.DeleteSlackWorkspaceIntegration)
				r.Post("/settings/integrations/slack/test", cfg.notificationHandler.TestSlackWorkspaceIntegration)
				r.Route("/notification-targets", func(r chi.Router) {
					r.Get("/", cfg.notificationHandler.ListTargets)
					r.Post("/", cfg.notificationHandler.CreateTarget)
					r.Patch("/{targetID}", cfg.notificationHandler.UpdateTarget)
					r.Delete("/{targetID}", cfg.notificationHandler.DeleteTarget)
				})
				r.Route("/notification-subscriptions", func(r chi.Router) {
					r.Get("/", cfg.notificationHandler.ListSubscriptions)
					r.Post("/", cfg.notificationHandler.CreateSubscription)
					r.Patch("/{subscriptionID}", cfg.notificationHandler.UpdateSubscription)
					r.Delete("/{subscriptionID}", cfg.notificationHandler.DeleteSubscription)
				})
			}

			if cfg.scmHandler != nil {
				r.Route("/settings/scm", func(r chi.Router) {
					r.Route("/github-apps", func(r chi.Router) {
						r.Get("/", cfg.scmHandler.ListGitHubAppRegistrations)
						r.Post("/", cfg.scmHandler.CreateGitHubAppRegistration)
						r.Get("/{registrationID}", cfg.scmHandler.GetGitHubAppRegistration)
					})
					r.Route("/connections", func(r chi.Router) {
						r.Get("/", cfg.scmHandler.ListConnections)
						r.Post("/github-app-installations", cfg.scmHandler.CreateGitHubAppInstallationConnection)
						r.Get("/{connectionID}", cfg.scmHandler.GetConnection)
						r.Patch("/{connectionID}", cfg.scmHandler.PatchConnection)
						r.Post("/{connectionID}/test", cfg.scmHandler.TestConnection)
					})
					r.Route("/repositories", func(r chi.Router) {
						r.Get("/", cfg.scmHandler.ListRegisteredRepositories)
						r.Post("/", cfg.scmHandler.CreateRegisteredRepository)
						r.Get("/{repositoryID}", cfg.scmHandler.GetRegisteredRepository)
						r.Post("/{repositoryID}/refresh", cfg.scmHandler.RefreshRegisteredRepository)
					})
				})
			}

			r.Route("/builds", func(r chi.Router) {
				r.Post("/", buildHandler.CreateBuild)
				r.Post("/pipeline", buildHandler.CreatePipelineBuild)
				r.Post("/repo", buildHandler.CreateRepoBuild)
				r.Post("/jobs/{jobID}/retry", buildHandler.RetryJob)
				r.Get("/", buildHandler.ListBuilds)
				r.Get("/{buildID}", buildHandler.GetBuild)
				if cfg.applicationReleaseHandler != nil {
					r.Get("/{buildID}/application-release", cfg.applicationReleaseHandler.GetByBuild)
				}
				r.Get("/{buildID}/artifact-triggers", buildHandler.GetBuildArtifactTriggers)
				r.Post("/{buildID}/rerun", buildHandler.RerunBuild)
				r.Get("/{buildID}/steps", buildHandler.GetBuildSteps)
				r.Get("/{buildID}/steps/{stepIndex}/logs", buildHandler.GetBuildStepLogs)
				r.Get("/{buildID}/steps/{stepIndex}/logs/stream", buildHandler.StreamBuildStepLogs)
				r.Get("/{buildID}/logs", buildHandler.GetBuildLogs)
				r.Get("/{buildID}/artifacts", buildHandler.GetBuildArtifacts)
				r.Get("/{buildID}/artifacts/{artifactID}/download", buildHandler.DownloadBuildArtifact)
				r.Post("/{buildID}/queue", buildHandler.QueueBuild)
				r.Post("/{buildID}/start", buildHandler.StartBuild)
				r.Post("/{buildID}/complete", buildHandler.CompleteBuild)
				r.Post("/{buildID}/fail", buildHandler.FailBuild)
				r.Post("/{buildID}/cancel", buildHandler.CancelBuild)
			})
			r.Post("/artifact-trigger-deliveries/{deliveryID}/retry", buildHandler.RetryArtifactTriggerDelivery)
			if cfg.applicationReleaseHandler != nil {
				r.Get("/application-releases/{releaseID}", cfg.applicationReleaseHandler.Get)
				r.Post("/application-releases/{releaseID}/channels/stable", cfg.applicationReleaseHandler.PromoteStable)
			}

			r.Route("/jobs", func(r chi.Router) {
				r.Post("/", jobHandler.CreateJob)
				r.Get("/", jobHandler.ListJobs)
				r.Get("/resolve", jobHandler.ResolveJob)
				r.Get("/{jobID}", jobHandler.GetJob)
				r.Put("/{jobID}", jobHandler.UpdateJob)
				r.Get("/{jobID}/builds", jobHandler.ListJobBuilds)
				r.Post("/{jobID}/run", jobHandler.RunNow)
				if versionTagHandler != nil {
					r.Post("/{jobID}/version-tags", versionTagHandler.CreateJobVersionTags)
					r.Get("/{jobID}/version-tags", versionTagHandler.ListJobVersionTags)
				}
			})

			if projectHandler != nil {
				r.Route("/projects", func(r chi.Router) {
					r.Get("/", projectHandler.ListProjects)
					r.Post("/", projectHandler.CreateProject)
					r.Get("/{id}", projectHandler.GetProject)
					r.Patch("/{id}", projectHandler.UpdateProject)
					r.Delete("/{id}", projectHandler.DeleteProject)
					r.Get("/{id}/jobs", projectHandler.ListProjectJobs)
					if cfg.projectMembershipHandler != nil {
						r.Get("/{id}/members", cfg.projectMembershipHandler.ListProjectMembers)
						r.Put("/{id}/members/{user_id}", cfg.projectMembershipHandler.UpsertProjectMember)
						r.Patch("/{id}/members/{user_id}", cfg.projectMembershipHandler.UpdateProjectMember)
						r.Delete("/{id}/members/{user_id}", cfg.projectMembershipHandler.DeleteProjectMember)
					}
				})
			}

			if artifactHandler != nil {
				r.Get("/artifacts/catalog", artifactHandler.ListArtifactCatalog)
				r.Get("/artifacts", artifactHandler.ListArtifacts)
			}

			if versionTagHandler != nil {
				r.Get("/artifacts/{artifactID}/version-tags", versionTagHandler.ListArtifactVersionTags)
				r.Get("/managed-image-versions/{managedImageVersionID}/version-tags", versionTagHandler.ListManagedImageVersionTags)
			}

			if artifactHandler != nil {
				r.Get("/artifacts/{artifactID}", artifactHandler.GetArtifact)
			}

			if credentialHandler != nil {
				r.Route("/source-credentials", func(r chi.Router) {
					r.Post("/", credentialHandler.CreateSourceCredential)
					r.Get("/", credentialHandler.ListSourceCredentials)
					r.Get("/{credentialID}", credentialHandler.GetSourceCredential)
					r.Put("/{credentialID}", credentialHandler.UpdateSourceCredential)
					r.Delete("/{credentialID}", credentialHandler.DeleteSourceCredential)
				})
			}
		})
	})

	return r
}

// limitRequestBody returns a middleware that caps the request body size for
// mutating HTTP methods (POST, PUT, PATCH). GET, HEAD, DELETE, and OPTIONS
// requests are passed through unchanged.
func limitRequestBody(maxBytes int64) func(nethttp.Handler) nethttp.Handler {
	return func(next nethttp.Handler) nethttp.Handler {
		return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			if r.URL.Path == "/api/internal/workspace-helper/publish" || r.URL.Path == "/api/internal/workspace-helper/cache/restore" || r.URL.Path == "/api/internal/workspace-helper/cache/save" || r.URL.Path == "/api/internal/workspace-helper/artifacts/upload" {
				next.ServeHTTP(w, r)
				return
			}
			switch r.Method {
			case nethttp.MethodPost, nethttp.MethodPut, nethttp.MethodPatch:
				r.Body = nethttp.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// requireSecret returns a middleware that validates the X-Coyote-Secret header
// against the configured secret. Requests with a missing or incorrect secret
// are rejected with 401 Unauthorized.
func requireSecret(secret string) func(nethttp.Handler) nethttp.Handler {
	configured := strings.TrimSpace(secret) != ""
	return func(next nethttp.Handler) nethttp.Handler {
		return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			if !configured || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Coyote-Secret")), []byte(secret)) != 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(nethttp.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(api.ErrorResponse{
					Error: api.ErrorBody{Code: "unauthorized", Message: "invalid or missing secret"},
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
