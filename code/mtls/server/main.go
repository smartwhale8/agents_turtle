// Minimal SPIFFE mTLS echo server.
//
// Demonstrates two properties end-to-end:
//  1. The server gets its own TLS identity from the SPIFFE Workload API
//     without holding any pre-shared secret.
//  2. Incoming connections are verified to be workloads in the same trust
//     domain, and the caller's SPIFFE ID is extracted from the peer
//     certificate and echoed back to them.
//
// No application-level authorization is enforced here. That is intentional;
// this milestone proves authentication. Authorization (who is allowed to
// call which endpoint with which scope) is the subject of later work.
package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/workloadapi"
)

const (
	defaultSocketPath    = "unix:///spiffe-workload-api/spire-agent.sock"
	defaultListenAddr    = ":8443"
	defaultTrustDomainID = "oricastle.demo"
)

type echoResponse struct {
	HelloFrom string `json:"hello_from"`
	YouAre    string `json:"you_are"`
	At        string `json:"at"`
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	socketPath := getenv("SPIFFE_ENDPOINT_SOCKET", defaultSocketPath)
	listenAddr := getenv("LISTEN_ADDR", defaultListenAddr)
	trustDomainStr := getenv("SPIFFE_TRUST_DOMAIN", defaultTrustDomainID)

	trustDomain, err := spiffeid.TrustDomainFromString(trustDomainStr)
	if err != nil {
		log.Fatalf("invalid trust domain %q: %v", trustDomainStr, err)
	}

	source, err := workloadapi.NewX509Source(ctx,
		workloadapi.WithClientOptions(workloadapi.WithAddr(socketPath)))
	if err != nil {
		log.Fatalf("workload API connection failed: %v", err)
	}
	defer source.Close()

	svid, err := source.GetX509SVID()
	if err != nil {
		log.Fatalf("no SVID available: %v", err)
	}
	log.Printf("server SVID: %s", svid.ID)
	log.Printf("trust domain: %s", trustDomain)

	// Require mutual TLS and verify peer SPIFFE ID is a member of our trust domain.
	tlsCfg := tlsconfig.MTLSServerConfig(source, source, tlsconfig.AuthorizeMemberOf(trustDomain))

	mux := http.NewServeMux()
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
			http.Error(w, "no peer certificate", http.StatusUnauthorized)
			return
		}
		peer := r.TLS.PeerCertificates[0]
		if len(peer.URIs) == 0 {
			http.Error(w, "peer certificate has no URI SAN", http.StatusUnauthorized)
			return
		}
		callerID, err := spiffeid.FromURI(peer.URIs[0])
		if err != nil {
			http.Error(w, "peer URI is not a valid SPIFFE ID: "+err.Error(), http.StatusUnauthorized)
			return
		}

		log.Printf("request from %s", callerID)

		resp := echoResponse{
			HelloFrom: svid.ID.String(),
			YouAre:    callerID.String(),
			At:        time.Now().UTC().Format(time.RFC3339),
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           mux,
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("listening on %s", listenAddr)
		errCh <- srv.ListenAndServeTLS("", "")
	}()

	select {
	case <-ctx.Done():
		log.Printf("shutting down")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown error: %v", err)
		}
	case err := <-errCh:
		if err != http.ErrServerClosed {
			log.Fatalf("server failed: %v", err)
		}
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
