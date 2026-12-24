package client

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yandex-cloud/go-genproto/yandex/cloud/dns/v1"
	op "github.com/yandex-cloud/go-genproto/yandex/cloud/operation"
	"github.com/yandex-cloud/go-sdk/operation"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestListRecordPages(t *testing.T) {
	for _, fail := range []bool{false, true} {
		calls := 0
		cause := errors.New("second page failed")
		records, err := listRecordPages("zone", func(req *dns.ListDnsZoneRecordSetsRequest) (*dns.ListDnsZoneRecordSetsResponse, error) {
			calls++
			require.Equal(t, "zone", req.DnsZoneId)
			if calls == 1 {
				require.Empty(t, req.PageToken)
				return &dns.ListDnsZoneRecordSetsResponse{RecordSets: []*dns.RecordSet{{Name: "first"}}, NextPageToken: "next"}, nil
			}
			require.Equal(t, 2, calls)
			require.Equal(t, "next", req.PageToken)
			if fail {
				return nil, cause
			}
			return &dns.ListDnsZoneRecordSetsResponse{RecordSets: []*dns.RecordSet{{Name: "second"}}}, nil
		})
		require.Equal(t, 2, calls)
		if fail {
			require.ErrorIs(t, err, cause)
			require.Nil(t, records)
		} else {
			require.NoError(t, err)
			require.Equal(t, []RecordSet{{Name: "first"}, {Name: "second"}}, records)
		}
	}
}

type operationClient struct {
	operation.Client
	get func(context.Context, *op.GetOperationRequest) (*op.Operation, error)
}

func (c operationClient) Get(ctx context.Context, req *op.GetOperationRequest, _ ...grpc.CallOption) (*op.Operation, error) {
	return c.get(ctx, req)
}

func TestRunUpsert(t *testing.T) {
	t.Run("submission error", func(t *testing.T) {
		cause := errors.New("rejected")
		err := runUpsert(t.Context(), func(context.Context) (*operation.Operation, error) { return nil, cause })
		require.ErrorIs(t, err, cause)
	})
	for _, test := range []struct {
		name    string
		failure *op.Operation_Error
		want    string
	}{
		{"completed", nil, ""},
		{"operation failed", &op.Operation_Error{Error: status.New(codes.PermissionDenied, "denied").Proto()}, "denied"},
	} {
		t.Run(test.name, func(t *testing.T) {
			polled := false
			client := operationClient{get: func(ctx context.Context, req *op.GetOperationRequest) (*op.Operation, error) {
				polled = true
				require.Equal(t, "op1", req.OperationId)
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				require.LessOrEqual(t, time.Until(deadline), 10*time.Second)
				result := &op.Operation{Id: "op1", Done: true}
				if test.failure != nil {
					result.Result = test.failure
				}
				return result, nil
			}}
			err := runUpsert(t.Context(), func(context.Context) (*operation.Operation, error) {
				return operation.New(client, &op.Operation{Id: "op1"}), nil
			})
			require.True(t, polled)
			if test.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, test.want)
				require.ErrorContains(t, err, "op1")
			}
		})
	}
	t.Run("cancel during polling", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := operationClient{get: func(ctx context.Context, _ *op.GetOperationRequest) (*op.Operation, error) {
			cancel()
			return nil, ctx.Err()
		}}
		err := runUpsert(ctx, func(context.Context) (*operation.Operation, error) {
			return operation.New(client, &op.Operation{Id: "op2"}), nil
		})
		require.ErrorContains(t, err, "context canceled")
	})
}
