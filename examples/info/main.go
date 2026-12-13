// Command info calls GET /api/v1/admin/info and prints the Engine version and readiness.
//
//	go run ./examples/info
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	busbar "github.com/GetBusbar/busbar-go"
)

func main() {
	endpoint := envOr("BUSBAR_ENDPOINT", "http://localhost:8081")
	token := os.Getenv("BUSBAR_ADMIN_TOKEN")

	// Send the admin credential as an Authorization bearer token on every request.
	client, err := busbar.NewClientWithResponses(
		endpoint,
		busbar.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+token)
			return nil
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := client.GetInfoWithResponse(ctx)
	if err != nil {
		log.Fatal(err)
	}
	if status := resp.StatusCode(); status != http.StatusOK {
		log.Fatalf("unexpected status %d", status)
	}
	if resp.JSON200 == nil {
		log.Fatal("HTTP 200 response did not include a JSON body")
	}

	// resp.JSON200 is *InfoView and exposes the Engine build and readiness.
	info := resp.JSON200
	fmt.Println("busbar version:", info.Version)
	fmt.Println("ready:", info.Readiness.Ready)
	fmt.Println("config generation:", info.ConfigGeneration)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
