package seanet

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
	"github.com/netkitcloud/sdk-go/common"
	"github.com/netkitcloud/sdk-go/seanet/dto"
	"github.com/netkitcloud/sdk-go/seanet/param"
)

func newProductDeviceTestClient(t *testing.T, handler http.HandlerFunc) *SeanetClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(&SeanetClientOptions{Host: server.URL, AccessKey: "test-ak", AccessSecret: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestListProductModel(t *testing.T) {
	for _, tc := range []struct {
		name, body, wantError string
	}{
		{name: "pagination", body: `{"status":true,"code":0,"current":2,"per_page":3,"total":7,"data":[{"id":"m1","name":"Model One","product_key":"p1"}]}`},
		{name: "business error", body: `{"status":false,"code":40001,"message":"model listing denied"}`, wantError: "model listing denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newProductDeviceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				query := r.URL.Query()
				if r.Method != http.MethodGet || r.URL.Path != "/product_model" || query.Get("current") != "2" || query.Get("per_page") != "3" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				io.WriteString(w, tc.body)
			})
			got, err := client.ListProductModel(common.PaginationParams{Current: 2, PerPage: 3})
			if tc.wantError != "" {
				if err == nil || err.Error() != tc.wantError {
					t.Fatalf("error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := []dto.ProductModel{{Id: "m1", Name: "Model One", ProductKey: "p1"}}
			if !got.Status || got.Code != 0 || got.Current != 2 || got.Perpage != 3 || got.Total != 7 || !reflect.DeepEqual(got.Data, want) {
				t.Fatalf("unexpected response: %+v", got)
			}
		})
	}
}

func TestCreateDeviceRequiredFields(t *testing.T) {
	client := newProductDeviceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid parameters reached server: %s %s", r.Method, r.URL)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	})
	for _, tc := range []struct {
		field string
		input param.CreateDevice
	}{
		{field: "Sn", input: param.CreateDevice{ProductKey: "p1"}},
		{field: "ProductKey", input: param.CreateDevice{Sn: []string{"sn1"}}},
	} {
		t.Run(tc.field, func(t *testing.T) {
			err := client.CreateDevice(&tc.input)
			var validationErrors validator.ValidationErrors
			if !errors.As(err, &validationErrors) || len(validationErrors) != 1 ||
				validationErrors[0].Field() != tc.field || validationErrors[0].Tag() != "required" {
				t.Fatalf("error = %v, want required validation error for %s", err, tc.field)
			}
		})
	}
}

func TestCreateDeviceRequestAndError(t *testing.T) {
	for _, tc := range []struct {
		name, body, wantError string
		status                int
	}{
		{name: "created", status: http.StatusOK, body: `{"status":true,"code":0}`},
		{name: "HTTP error", status: http.StatusConflict, body: `{"status":false,"message":"duplicate serial"}`, wantError: "http status: 409 body: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := param.CreateDevice{Sn: []string{"sn1", "sn2"}, ProductKey: "p1", ProductModelId: "m1"}
			client := newProductDeviceTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/device" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				var body struct {
					Sn             []string `json:"sn"`
					ProductKey     string   `json:"product_key"`
					ProductModelID string   `json:"product_model_id"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
					http.Error(w, "invalid request body", http.StatusBadRequest)
					return
				}
				if !reflect.DeepEqual(body.Sn, input.Sn) || body.ProductKey != input.ProductKey || body.ProductModelID != input.ProductModelId {
					t.Errorf("unexpected request body: %+v", body)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			err := client.CreateDevice(&input)
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), tc.wantError) || !strings.HasSuffix(err.Error(), tc.body) {
				t.Fatalf("error = %v, want HTTP status and original body", err)
			}
		})
	}
}
