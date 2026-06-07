package classify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOpenRouterClientUsesFreeRouterStructuredOutputs(t *testing.T) {
	var request map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{"model":"some/free:model","choices":[{"message":{"role":"assistant","content":"` + escapedValidPayload() + `"}}]}`))
	}))
	defer server.Close()

	resp, err := (OpenRouterClient{
		APIKey: "test-key",
		URL:    server.URL,
	}).Classify(context.Background(), ClassifyRequest{
		RedactedContent: "please review route dispatch tests tomorrow",
		LocalTime:       time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.ModelUsed != "some/free:model" {
		t.Fatalf("model used = %q", resp.ModelUsed)
	}
	if request["model"] != "openrouter/free" {
		t.Fatalf("model = %#v", request["model"])
	}
	responseFormat := request["response_format"].(map[string]any)
	if responseFormat["type"] != "json_schema" {
		t.Fatalf("response_format.type = %#v", responseFormat["type"])
	}
	jsonSchema := responseFormat["json_schema"].(map[string]any)
	if jsonSchema["name"] != "qnotesd_classification" || jsonSchema["strict"] != true {
		t.Fatalf("json_schema = %#v", jsonSchema)
	}
	provider := request["provider"].(map[string]any)
	if provider["require_parameters"] != true {
		t.Fatalf("provider = %#v", provider)
	}
}

func TestOpenRouterClientSurfacesErrorPayload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"error":{"message":"No endpoints found that support response_format"}}`))
	}))
	defer server.Close()

	_, err := (OpenRouterClient{APIKey: "test-key", URL: server.URL}).Classify(context.Background(), ClassifyRequest{})
	if err == nil || err.Error() != "openrouter error: No endpoints found that support response_format" {
		t.Fatalf("error = %v", err)
	}
}

func escapedValidPayload() string {
	data, err := json.Marshal(validPayload("open", 0.91, "review route dispatch tests", nil))
	if err != nil {
		panic(err)
	}
	return string(data[1 : len(data)-1])
}
