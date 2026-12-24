package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHealthDuringStartup(t *testing.T) {
	var ready atomic.Bool
	handler := healthHandler(&ready)
	probe := func() int {
		response := httptest.NewRecorder()
		handler(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		return response.Code
	}
	require.Equal(t, http.StatusInternalServerError, probe())
	done := make(chan struct{})
	go func() {
		ready.Store(true)
		close(done)
	}()
	require.Contains(t, []int{http.StatusOK, http.StatusInternalServerError}, probe())
	<-done
	require.Equal(t, http.StatusOK, probe())
}
