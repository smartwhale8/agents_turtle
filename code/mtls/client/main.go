// Minimal SPIFFE mTLS echo client.
//
// The client fetches its own SVID from the Workload API, connects to the
// server over mutual TLS, and requires the server's SPIFFE ID to match an
// expected value. If the server presents any other identity the connection
// is refused, even if the certificate itself chains to our trust bundle.
//
// This pairs with code/mtls/server and is deployed as a Pod in the demo
// cluster. See demo/workloads/mtls-*.yaml for the Kubernetes manifests.
package main

import (
	"context"
	"io"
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
	defaultSocketPath     = "unix:///spiffe-workload-api/spire-agent.sock"
	defaultServerURL      = "https://mtls-server:8443/echo"
	defaultExpectedSvrID  = "spiffe://oricastle.demo/ns/agents/sa/mtls-server"
	defaultRequestEvery   = 15 * time.Second
	requestTimeout        = 10 * time.Second
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	socketPath := getenv("SPIFFE_ENDPOINT_SOCKET", defaultSocketPath)
	serverURL := getenv("SERVER_URL", defaultServerURL)
	expectedServerIDStr := getenv("EXPECTED_SERVER_ID", defaultExpectedSvrID)

	expectedServerID, err := spiffeid.FromString(expectedServerIDStr)
	if err != nil {
		log.Fatalf("invalid expected server ID %q: %v", expectedServerIDStr, err)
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
	log.Printf("client SVID: %s", svid.ID)
	log.Printf("expected server: %s", expectedServerID)

	// Require mutual TLS and require the server present exactly this SPIFFE ID.
	tlsCfg := tlsconfig.MTLSClientConfig(source, source, tlsconfig.AuthorizeID(expectedServerID))

	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
		Timeout:   requestTimeout,
	}

	ticker := time.NewTicker(defaultRequestEvery)
	defer ticker.Stop()

	callOnce(client, serverURL)
	for {
		select {
		case <-ctx.Done():
			log.Printf("shutting down")
			return
		case <-ticker.C:
			callOnce(client, serverURL)
		}
	}
}

func callOnce(c *http.Client, url string) {
	resp, err := c.Get(url)
	if err != nil {
		log.Printf("request failed: %v", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	log.Printf("response (%s): %s", resp.Status, string(body))
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
