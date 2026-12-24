/*
Copyright 2025 YIVA BULUT.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	log "github.com/sirupsen/logrus"

	"external-dns-yandex-webhook/internal/yandex/client"

	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
	"sigs.k8s.io/external-dns/provider"
)

// yandex provider type
type yandexProvider struct {
	provider.BaseProvider
	client client.YandexDNSClient

	// only consider hosted zones managing domains ending in this suffix
	domainFilter endpoint.DomainFilter
	dryRun       bool
}

// NewYandexProvider initializes a new Yandex Cloud DNS based Provider
func NewYandexProvider(domainFilter endpoint.DomainFilter, dryRun bool, client client.YandexDNSClient) provider.Provider {
	return &yandexProvider{
		client:       client,
		domainFilter: domainFilter,
		dryRun:       dryRun,
	}
}

// normalizeDNSName converts a DNS name to a canonical form, so that we can use string equality
// it: removes space, converts to lower case, ensures there is a trailing dot
func normalizeDNSName(dnsName string) string {
	s := strings.TrimSpace(strings.ToLower(dnsName))
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// getZones returns a map of zone name to zone ID
func (p yandexProvider) getZones(ctx context.Context) (map[string]string, error) {
	result := make(map[string]string)

	zones, err := p.client.ListZones(ctx)
	if err != nil {
		return nil, err
	}

	for _, zone := range zones {
		if !p.domainFilter.Match(zone.Name) {
			continue
		}
		result[zone.Name] = zone.ID
	}

	return result, nil
}

func (p yandexProvider) getHostZoneID(hostname string, managedZones map[string]string) (string, error) {
	longestZoneLength := 0
	resultID := ""

	hostname = normalizeDNSName(hostname)

	for zoneName, zoneID := range managedZones {
		normalizedZoneName := normalizeDNSName(zoneName)
		if hostname == normalizedZoneName || strings.HasSuffix(hostname, "."+normalizedZoneName) {
			if len(zoneName) > longestZoneLength {
				longestZoneLength = len(zoneName)
				resultID = zoneID
			}
		}
	}

	if resultID == "" {
		return "", fmt.Errorf("no matching zone found for %s", hostname)
	}

	return resultID, nil
}

func (p yandexProvider) Records(ctx context.Context) ([]*endpoint.Endpoint, error) {
	zones, err := p.getZones(ctx)
	if err != nil {
		return nil, err
	}

	var endpoints []*endpoint.Endpoint

	for zoneName, zoneID := range zones {
		recordSets, err := p.client.ListRecordSets(ctx, zoneID)
		if err != nil {
			return nil, err
		}

		for _, recordSet := range recordSets {
			if recordSet.Type == "SOA" || recordSet.Type == "NS" {
				continue
			}

			name := recordSet.Name
			if !strings.HasSuffix(name, zoneName) {
				name = name + "." + zoneName
			}

			name = normalizeDNSName(name)

			ep := endpoint.NewEndpointWithTTL(name, recordSet.Type, endpoint.TTL(recordSet.TTL), recordSet.Data...)

			endpoints = append(endpoints, ep)
		}
	}

	return endpoints, nil
}

type recordKey struct {
	name, recordType string
}

type recordChange struct {
	record   client.RecordSet
	deleting bool
}

func (p yandexProvider) ApplyChanges(ctx context.Context, changes *plan.Changes) error {
	zones, err := p.getZones(ctx)
	if err != nil {
		return err
	}

	sets := make(map[recordKey]*recordChange)
	add := func(ep *endpoint.Endpoint, deleting bool) {
		key := recordKey{normalizeDNSName(ep.DNSName), ep.RecordType}
		change := sets[key]
		// A replacement already specifies the entire desired set for this name and type.
		if change != nil && deleting && !change.deleting {
			return
		}
		if change == nil {
			ttl := int64(300)
			if deleting && ep.RecordTTL > 0 {
				ttl = int64(ep.RecordTTL)
			}
			change = &recordChange{
				record:   client.RecordSet{Name: key.name, Type: key.recordType, TTL: ttl},
				deleting: deleting,
			}
			sets[key] = change
		}
		for _, target := range ep.Targets {
			// NewEndpointWithTTL strips the final dot from absolute CNAME targets.
			if deleting && ep.RecordType == "CNAME" && target != "" && !strings.HasSuffix(target, ".") {
				target += "."
			}
			if !slices.Contains(change.record.Data, target) {
				change.record.Data = append(change.record.Data, target)
			}
		}
	}

	for _, ep := range changes.Create {
		add(ep, false)
	}
	for _, ep := range changes.UpdateNew {
		add(ep, false)
	}
	for _, ep := range changes.Delete {
		add(ep, true)
	}

	for _, change := range sets {
		if err := p.upsertRecordSet(ctx, change, zones); err != nil {
			return err
		}
	}
	return nil
}

func (p yandexProvider) upsertRecordSet(ctx context.Context, change *recordChange, zones map[string]string) error {
	rs := change.record
	zoneID, err := p.getHostZoneID(rs.Name, zones)
	if err != nil {
		return fmt.Errorf("resolve zone for %s %s: %w", rs.Name, rs.Type, err)
	}

	req := client.UpsertRequest{DnsZoneID: zoneID}
	operation := "replace"
	if change.deleting {
		operation = "delete"
		req.Deletions = []client.RecordSet{rs}
	} else {
		req.Replacements = []client.RecordSet{rs}
	}
	if len(rs.Data) == 0 || slices.Contains(rs.Data, "") {
		return fmt.Errorf("%s %s %s in zone %s: missing record data", operation, rs.Name, rs.Type, zoneID)
	}

	entry := log.WithFields(log.Fields{
		"operation": operation, "name": rs.Name, "type": rs.Type,
		"zone_id": zoneID, "ttl": rs.TTL, "target_count": len(rs.Data),
	})
	if p.dryRun {
		entry.Info("Would apply DNS record change")
		return nil
	}
	if err := p.client.UpsertRecordSets(ctx, req); err != nil {
		return fmt.Errorf("%s %s %s in zone %s: %w", operation, rs.Name, rs.Type, zoneID, err)
	}
	entry.Info("Submitted DNS record change")
	return nil
}
