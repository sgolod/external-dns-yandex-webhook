package provider

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/provider/webhook/api"

	"external-dns-yandex-webhook/internal/yandex/client"
)

func TestWebhookSyncV1(t *testing.T) {
	m := NewMockYandexClient()
	m.SetZones([]client.Zone{{ID: "zone", Name: "example.org."}})
	m.SetRecordSets("zone", []client.RecordSet{{Name: "old.example.org.", Type: "A", TTL: 120, Data: []string{"192.0.2.1"}}})
	server := api.WebhookServer{Provider: NewYandexProvider(endpoint.NewDomainFilter(nil), false, m)}
	response := httptest.NewRecorder()
	server.RecordsHandler(response, httptest.NewRequest(http.MethodGet, "/records", nil))
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "application/external.dns.webhook+json;version=1", response.Header().Get("Content-Type"))
	require.Contains(t, response.Body.String(), "old.example.org")
	payload := `{"delete":[{"dnsName":"old.example.org","recordType":"A","recordTTL":120,"targets":["192.0.2.1"]}],"create":[{"dnsName":"new.example.org","recordType":"A","recordTTL":60,"targets":["192.0.2.2"]}]}`
	response = httptest.NewRecorder()
	server.RecordsHandler(response, httptest.NewRequest(http.MethodPost, "/records", strings.NewReader(payload)))
	require.Equal(t, http.StatusNoContent, response.Code)
	require.ElementsMatch(t, []client.UpsertRequest{
		{DnsZoneID: "zone", Deletions: []client.RecordSet{{Name: "old.example.org.", Type: "A", TTL: 120, Data: []string{"192.0.2.1"}}}},
		{DnsZoneID: "zone", Replacements: []client.RecordSet{{Name: "new.example.org.", Type: "A", TTL: 60, Data: []string{"192.0.2.2"}}}},
	}, m.GetUpsertCalls())
}
