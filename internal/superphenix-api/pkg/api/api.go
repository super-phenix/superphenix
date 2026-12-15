package api

import (
	"context"
	l "log"
	"os"
	"time"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/app"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/metrics"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/opentelemetry/tracing"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/server"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// Run boots the API and serves the public API in the foreground, the admin and health APIs in the background. It
// blocks. extraConfig, when not nil, loads configuration keys that config.Config does not declare, after it.
//
//	@title									Superphenix API
//	@version								0.1
//	@description							Superphenix HTTP API
//
//	@contact.name							API Support
//	@contact.url							https://superphenix.net
//	@contact.email							contact@superphenix.net
//
//	@BasePath								/api
//
//	@securityDefinitions.apiKey				Kratos
//	@in										header
//	@name									ory_kratos_session
//	@description							Session cookie for authentication service Kratos. Used to get Refresh and Access Token used in Superphenix API
//
//	@securityDefinitions.apiKey				RefreshToken
//	@in										header
//	@name									session
//	@description							Refresh token with longer validity. Used to generate a new access token within the validity of the token.
//
//	@securityDefinitions.apiKey				Bearer
//	@in										header
//	@name									Authorization
//	@description							Access token used to check user access in Superphenix API.
//	@scope.OrganizationRead					Grants read access to organization
//	@scope.OrganizationWrite				Grants write access to organization
//	@scope.OrganizationIAMRead				Grants read access to organization IAM
//	@scope.OrganizationIAMWrite				Grants write access to organization IAM
//	@scope.OrganizationBillingRead			Grants read access to organization billing
//	@scope.OrganizationBillingWrite			Grants write access to organization billing
//	@scope.OrganizationAuditLogRead			Grants read access to the organization audit log
//	@scope.OrganizationAuditLogWrite		Grants write access to the organization audit log retention
//	@scope.OrganizationProjectManagement	Grants project management access in organization
//	@scope.ProjectInstanceRead				Grants read access to instance in project
//	@scope.ProjectInstanceTerminal			Grants terminal access to instance in project
//	@scope.ProjectInstanceControl			Grants control (start, stop) access to instance in project
//	@scope.ProjectInstanceWrite				Grants write access to instance in project
//	@scope.ProjectSnapshotRead				Grants read access to Snapshot and Instance Snapshot in project
//	@scope.ProjectSnapshotWrite				Grants write access to Snapshot and Instance Snapshot in project
//	@scope.ProjectDiskRead					Grants read access to Disk in project
//	@scope.ProjectDiskWrite					Grants write access to Disk in project
//	@scope.ProjectVPCRead					Grants read access to VPC in project
//	@scope.ProjectVPCWrite					Grants write access to VPC in project
//	@scope.ProjectSubnetRead				Grants read access to Subnet in project
//	@scope.ProjectSubnetWrite				Grants write access to Subnet in project
//	@scope.ProjectEipRead					Grants read access to EIP in project
//	@scope.ProjectEipWrite					Grants write access to EIP in project
//	@scope.ProjectEipRead					Grants read access to LoadBalancer in project
//	@scope.ProjectEipWrite					Grants write access to LoadBalancer in project
//	@scope.ProjectSSHRead					Grants read access to SSH in project
//	@scope.ProjectSSHWrite					Grants write access to SSH in project
//
//	@securityDefinitions.apiKey				AdminSecret
//	@in										header
//	@name									Secret
//	@description							Admin secret of the API configuration (adminHttp.authSecret), for the admin API, served on its own port.
func Run(p server.Providers, extraConfig func() error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer tracing.StopTracing(ctx)

	loadConfig(extraConfig)
	startLogging()
	startTracing()
	startMetrics()
	spxId.SetFrameworkPrefix(config.Global.SpxPrefix)
	app.StartGarbageCollection(ctx, &config.Global)
	app.StartAuditLogGC(ctx, &config.Global)
	app.StartQuotaResync(ctx, &config.Global)

	log.Debug().Msg("Starting APIs")
	go startAdminHTTP(p)
	go startHealthHTTP(p)
	startHTTP(p)
}

func loadConfig(extraConfig func() error) {
	if err := config.LoadConfig(); err != nil {
		if err == config.FileNotFound {
			l.Print("Config file not found, falling back to environment variables and defaults")
		} else {
			l.Fatalf("An error occurred while loading config file: %v", err)
		}
	}
	if extraConfig != nil {
		if err := extraConfig(); err != nil {
			l.Fatalf("An error occurred while loading extra config: %v", err)
		}
	}
}

func startLogging() {
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	if config.Global.Logging.Pretty {
		log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: time.RFC3339}).With().Timestamp().Caller().Logger()
	} else {
		log.Logger = log.Logger.With().Timestamp().Caller().Logger()
	}

	log.Debug().Msg("Starting logging")
}

func startTracing() {
	if !config.Global.Tracing.Enabled {
		return
	}

	err := tracing.StartTracing()
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to start tracer")
	}

	log.Debug().Msg("Starting tracing")
}

func startMetrics() {
	if !config.Global.Metrics.Enabled {
		return
	}

	log.Debug().Msg("Starting collecting and exposing metrics")

	go func() {
		err := metrics.StartMetrics()
		if err != nil {
			log.Fatal().Err(err).Msg("Failed to start metric endpoint")
		}
	}()
}

func startHTTP(p server.Providers) {
	srv, err := server.InitializeServerWith(&config.Global, p)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize Public HTTP server")
	}
	if err := srv.Run(config.Global.PublicHTTP.Address); err != nil {
		log.Fatal().Err(err).Msg("Failed to start Public HTTP endpoint")
	}
}

func startAdminHTTP(p server.Providers) {
	if !config.Global.AdminHTTP.Enabled {
		return
	}
	srv, err := server.InitializeAdminServerWith(&config.Global, p)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize Admin HTTP server")
	}
	if err := srv.Run(config.Global.AdminHTTP.Address); err != nil {
		log.Fatal().Err(err).Msg("Failed to start Admin HTTP endpoint")
	}
}

func startHealthHTTP(p server.Providers) {
	if !config.Global.ReadinessProbe.Enabled {
		return
	}
	srv, err := server.InitializeHealthServerWith(&config.Global, p)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize Health HTTP server")
	}
	if err := srv.Run(config.Global.ReadinessProbe.Address); err != nil {
		log.Fatal().Err(err).Msg("Failed to start Health HTTP endpoint")
	}
}
