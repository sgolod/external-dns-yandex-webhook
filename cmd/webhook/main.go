package main

import (
	"fmt"
	"net"
	"net/http"
	"sync/atomic"

	log "github.com/sirupsen/logrus"

	"external-dns-yandex-webhook/internal/config"
	"external-dns-yandex-webhook/internal/yandex/client"
	"external-dns-yandex-webhook/internal/yandex/provider"

	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/provider/webhook/api"
)

func main() {
	log.SetLevel(log.DebugLevel)

	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("Error loading configuration: %v", err)
	}

	startedChan := make(chan struct{})
	var ready atomic.Bool

	go func() {
		<-startedChan
		log.Debugf("Webhook server started on port: :%d", cfg.Server.WebhookPort)
		ready.Store(true)
	}()

	log.Infof("Using folder ID: %s", cfg.FolderID)

	m := http.NewServeMux()
	m.Handle("/healthz", healthHandler(&ready))

	go func() {
		log.Debugf("Starting health server on port: :%d", cfg.Server.HealthPort)
		s := &http.Server{
			Addr:    fmt.Sprintf("0.0.0.0:%d", cfg.Server.HealthPort),
			Handler: m,
		}

		l, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", cfg.Server.HealthPort))
		if err != nil {
			log.Fatal(err)
		}
		err = s.Serve(l)
		if err != nil {
			log.Fatalf("health listener stopped: %s", err)
		}
	}()

	client, err := client.NewYandexClient(cfg.FolderID, cfg.AuthKeyFile)
	if err != nil {
		log.Fatalf("NewYandexClient: %v", err)
	}

	epf := endpoint.NewDomainFilter([]string{})
	provider := provider.NewYandexProvider(epf, false, client)
	api.StartHTTPApi(api.ServerOptions{
		Provider:     provider,
		StartedChan:  startedChan,
		ProviderPort: fmt.Sprintf(":%d", cfg.Server.WebhookPort),
	})
}

func healthHandler(ready *atomic.Bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}
}
