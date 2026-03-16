package main

import (
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	azureappinsights "github.com/microsoft/ApplicationInsights-Go/appinsights"
	"github.com/microsoft/ApplicationInsights-Go/appinsights/contracts"
	sloganappinsights "github.com/openclosed-dev/slogan/appinsights"
)

func main() {

	connectionString := strings.TrimSpace(os.Getenv("APPLICATIONINSIGHTS_CONNECTION_STRING"))
	if connectionString == "" {
		fmt.Fprintln(os.Stderr, "Error: APPLICATIONINSIGHTS_CONNECTION_STRING is not defined.")
		os.Exit(1)
	}

	handler, err := sloganappinsights.NewHandler(connectionString, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create log handler: %v\n", err)
		os.Exit(1)
	}
	defer handler.Close()

	logger := slog.New(handler)
	client, err := newTelemetryClient(connectionString)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create telemetry client: %v\n", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		tags := contracts.ContextTags{}
		tags.Operation().SetId(requestOperationID(r))
		tags.Operation().SetName(r.Method + " " + r.URL.Path)
		if userID := r.Header.Get("X-User-ID"); userID != "" {
			tags.User().SetId(userID)
		}

		ctx := sloganappinsights.WithTags(r.Context(), tags)
		logger.InfoContext(ctx, "handling request", "method", r.Method, "path", r.URL.Path)

		rw.WriteHeader(http.StatusOK)
		_, _ = rw.Write([]byte("ok\n"))

		trackRequest(client, tags, r, time.Since(start), rw.status)
	})

	addr := ":8080"
	fmt.Printf("listening on http://127.0.0.1%s\n", addr)
	fmt.Println("try: curl -H 'X-Request-ID: demo-op' -H 'X-User-ID: alice' http://127.0.0.1:8080/")

	if err := http.ListenAndServe(addr, mux); err != nil {
		fmt.Fprintf(os.Stderr, "Error: server failed: %v\n", err)
		os.Exit(1)
	}
}

func trackRequest(client azureappinsights.TelemetryClient, tags contracts.ContextTags, r *http.Request, duration time.Duration, statusCode int) {
	request := azureappinsights.NewRequestTelemetry(r.Method, requestURL(r), duration, strconv.Itoa(statusCode))
	request.Tags = maps.Clone(tags)
	client.Track(request)
}

func requestOperationID(r *http.Request) string {
	if requestID := r.Header.Get("X-Request-ID"); requestID != "" {
		return requestID
	}
	return strconv.FormatInt(time.Now().UnixNano(), 10)
}

func requestURL(r *http.Request) string {
	if r.URL.IsAbs() {
		return r.URL.String()
	}

	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}

	return (&url.URL{
		Scheme:   scheme,
		Host:     r.Host,
		Path:     r.URL.Path,
		RawQuery: r.URL.RawQuery,
	}).String()
}

func newTelemetryClient(connectionString string) (azureappinsights.TelemetryClient, error) {
	var instrumentationKey string
	var ingestionEndpoint string
	for _, part := range strings.Split(connectionString, ";") {
		key, value, found := strings.Cut(part, "=")
		if !found {
			continue
		}
		switch {
		case strings.EqualFold(strings.TrimSpace(key), "InstrumentationKey"):
			instrumentationKey = strings.TrimSpace(value)
		case strings.EqualFold(strings.TrimSpace(key), "IngestionEndpoint"):
			ingestionEndpoint = strings.TrimSpace(value)
		}
	}
	if instrumentationKey == "" {
		return nil, fmt.Errorf("connection string is missing InstrumentationKey")
	}

	config := &azureappinsights.TelemetryConfiguration{
		InstrumentationKey: instrumentationKey,
	}

	if ingestionEndpoint != "" {
		endpointURL, err := url.Parse(ingestionEndpoint)
		if err != nil {
			return nil, fmt.Errorf("invalid IngestionEndpoint: %w", err)
		}
		endpointURL.Path = "/v2/track"
		config.EndpointUrl = endpointURL.String()
	}

	return azureappinsights.NewTelemetryClientFromConfig(config), nil
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
