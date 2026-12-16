package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func TestParseLLMProviderFormBuiltinPreset(t *testing.T) {
	form := url.Values{
		"builtin_preset": {"anthropic"},
		"kind":           {"builtin"},
	}
	req := httptest.NewRequest(http.MethodPost, "/llm-providers", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	p, _, err := parseLLMProviderForm(req)
	if err != nil {
		t.Fatal(err)
	}
	if p.ProviderKey != "anthropic" || p.Name != "Anthropic" {
		t.Fatalf("got %#v", p)
	}

	form = url.Values{
		"builtin_preset": {ocr.BuiltinPresetOther},
		"provider_key":   {"my-gateway"},
		"name":           {"Gateway"},
		"kind":           {"builtin"},
	}
	req = httptest.NewRequest(http.MethodPost, "/llm-providers", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	p, _, err = parseLLMProviderForm(req)
	if err != nil || p.ProviderKey != "my-gateway" || p.Name != "Gateway" {
		t.Fatalf("other: %#v %v", p, err)
	}

	form = url.Values{
		"builtin_preset": {"anthropic"},
		"provider_key":   {"ignored"},
		"name":           {"Keep"},
		"kind":           {"custom"},
	}
	req = httptest.NewRequest(http.MethodPost, "/llm-providers", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	p, _, err = parseLLMProviderForm(req)
	if err != nil || p.ProviderKey != "ignored" || p.Name != "Keep" {
		t.Fatalf("custom ignores preset: %#v %v", p, err)
	}

	form = url.Values{
		"builtin_preset": {"tampered-key"},
		"provider_key":   {"fallback-key"},
		"name":           {"Fallback"},
		"kind":           {"builtin"},
	}
	req = httptest.NewRequest(http.MethodPost, "/llm-providers", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	p, _, err = parseLLMProviderForm(req)
	if err != nil || p.ProviderKey != "fallback-key" || p.Name != "Fallback" {
		t.Fatalf("invalid preset uses provider_key: %#v %v", p, err)
	}

	form = url.Values{
		"builtin_preset": {ocr.BuiltinPresetOther},
		"provider_key":   {"my-key"},
		"kind":           {"builtin"},
	}
	req = httptest.NewRequest(http.MethodPost, "/llm-providers", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	_, _, err = parseLLMProviderForm(req)
	if err == nil || err.Error() != "llm.form_name_required" {
		t.Fatalf("expected name-only error, got %v", err)
	}

	form = url.Values{"kind": {"builtin"}}
	req = httptest.NewRequest(http.MethodPost, "/llm-providers", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	_, _, err = parseLLMProviderForm(req)
	if err == nil || err.Error() != "llm.form_name_and_provider_key_required" {
		t.Fatalf("expected both missing error, got %v", err)
	}
}

func TestParseLLMProviderFormExtraHeaders(t *testing.T) {
	form := url.Values{
		"name":          {"Go"},
		"provider_key":  {"opencode-go"},
		"kind":          {"custom"},
		"api_base_url":  {"https://opencode.ai/zen/go/v1/responses"},
		"protocol":      {"openai-responses"},
		"extra_headers": {"x-opencode-session={ocr_session_key}\n"},
	}
	req := httptest.NewRequest(http.MethodPost, "/llm-providers", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	p, _, err := parseLLMProviderForm(req)
	if err != nil {
		t.Fatal(err)
	}
	if p.ExtraHeaders["x-opencode-session"] != "{ocr_session_key}" {
		t.Fatalf("headers: %#v", p.ExtraHeaders)
	}

	form.Set("extra_headers", "bad-header")
	req = httptest.NewRequest(http.MethodPost, "/llm-providers", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	_, _, err = parseLLMProviderForm(req)
	if err == nil || err.Error() != "llm.form_extra_headers_invalid" {
		t.Fatalf("expected invalid headers error, got %v", err)
	}
}

func TestParseLLMPairField(t *testing.T) {
	pid, mid, err := parseLLMPairField("0:0")
	if err != nil || pid != 0 || mid != 0 {
		t.Fatalf("empty: %d %d %v", pid, mid, err)
	}
	pid, mid, err = parseLLMPairField("3:9")
	if err != nil || pid != 3 || mid != 9 {
		t.Fatalf("pair: %d %d %v", pid, mid, err)
	}
	if _, _, err := parseLLMPairField("3"); err == nil {
		t.Fatal("expected error")
	}
	if _, _, err := parseLLMPairField("1:0"); err == nil {
		t.Fatal("expected partial reject")
	}
}

func TestPathID(t *testing.T) {
	r, err := http.NewRequest(http.MethodGet, "/llm-providers/12/edit", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.SetPathValue("id", "12")
	id, ok := pathID(r, "id")
	if !ok || id != 12 {
		t.Fatalf("got %d %v", id, ok)
	}
	r.SetPathValue("id", "abc")
	if _, ok := pathID(r, "id"); ok {
		t.Fatal("expected reject")
	}
}

func TestLLMPairOptionsIncludesDisabledCurrent(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/rm.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	s := &Server{store: st}

	pid, err := st.CreateLLMProvider(ctx, store.LLMProvider{
		Name: "off-prov", ProviderKey: "anthropic", Kind: "builtin", Enabled: true,
	}, "sk")
	if err != nil {
		t.Fatal(err)
	}
	mid, err := st.CreateLLMProviderModel(ctx, store.LLMProviderModel{
		ProviderID: pid, ModelName: "m1", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.GetLLMProviderModel(ctx, mid)
	if err != nil {
		t.Fatal(err)
	}
	m.Enabled = false
	if err := st.UpdateLLMProviderModel(ctx, m); err != nil {
		t.Fatal(err)
	}

	opts, err := s.llmPairOptions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := formatLLMPair(pid, mid)
	for _, o := range opts {
		if o.Value == want {
			t.Fatal("disabled pair must not appear without current")
		}
	}

	opts, err = s.llmPairOptionsWithCurrents(ctx, []store.LLMPair{{ProviderID: pid, ModelID: mid}})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range opts {
		if o.Value == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected current disabled pair %q in %#v", want, opts)
	}
}

func TestLLMProviderConnectionTest(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/rm.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()

	pid, err := st.CreateLLMProvider(ctx, store.LLMProvider{
		Name: "P", ProviderKey: "anthropic", Kind: "builtin", Enabled: false,
	}, "sk-stored-secret")
	if err != nil {
		t.Fatal(err)
	}
	mid, err := st.CreateLLMProviderModel(ctx, store.LLMProviderModel{
		ProviderID: pid, ModelName: "m1", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	binary := filepath.Join(dir, "fake-ocr")
	script := "#!/bin/sh\necho ok\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st, ocrBinary: binary}

	form := url.Values{
		"name":          {"P"},
		"provider_key":  {"anthropic"},
		"kind":          {"builtin"},
		"test_model_id": {strconv.FormatInt(mid, 10)},
		"clear_api_key": {"on"},
	}
	req := httptest.NewRequest(http.MethodPost, "/llm-providers/"+strconv.FormatInt(pid, 10)+"/test", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", strconv.FormatInt(pid, 10))
	rec := httptest.NewRecorder()
	s.llmProviderTest(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "接続に成功しました") && !strings.Contains(body, "Connection succeeded") {
		t.Fatalf("expected success flash, got: %s", body)
	}
	if strings.Contains(body, "sk-stored-secret") {
		t.Fatal("api key leaked into response")
	}
}

func TestLLMProviderConnectionTestNoModel(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/rm.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := &Server{store: st, ocrBinary: "ocr"}

	form := url.Values{
		"name":         {"P"},
		"provider_key": {"anthropic"},
		"kind":         {"builtin"},
		"api_key":      {"sk"},
	}
	req := httptest.NewRequest(http.MethodPost, "/llm-providers/test", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.llmProviderTest(rec, req)
	body, _ := io.ReadAll(rec.Body)
	if !strings.Contains(string(body), "モデルを指定") && !strings.Contains(string(body), "Specify a model") {
		t.Fatalf("expected no-model error: %s", body)
	}
}

func TestResolveConnectionTestModelInvalid(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/rm.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	pid, err := st.CreateLLMProvider(ctx, store.LLMProvider{
		Name: "P", ProviderKey: "anthropic", Kind: "builtin", Enabled: true,
	}, "sk")
	if err != nil {
		t.Fatal(err)
	}
	mid, err := st.CreateLLMProviderModel(ctx, store.LLMProviderModel{
		ProviderID: pid, ModelName: "m1", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := st.GetLLMProviderModel(ctx, mid)
	m.Enabled = false
	_ = st.UpdateLLMProviderModel(ctx, m)

	s := &Server{store: st}
	_, err = s.resolveConnectionTestModel(ctx, pid, true, false, llmProviderFormView{
		SelectedModelID: mid,
	})
	if err == nil || err.Error() != "llm.test_model_invalid" {
		t.Fatalf("got %v", err)
	}
}

func TestLLMProviderEditAndSaveWithoutRemoteRequests(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/rm.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("editing or saving contacted the provider: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	pid, err := st.CreateLLMProvider(ctx, store.LLMProvider{
		Name: "P", ProviderKey: "openai", Kind: "custom",
		APIBaseURL: srv.URL + "/v1", Protocol: "openai", Enabled: true,
	}, "sk-test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateLLMProviderModel(ctx, store.LLMProviderModel{
		ProviderID: pid, ModelName: "gpt-4", Enabled: true, Source: store.ModelSourceManual,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := st.SyncLLMProviderModels(ctx, pid, []string{"cached-model"}); err != nil {
		t.Fatal(err)
	}

	s := &Server{store: st}
	id := strconv.FormatInt(pid, 10)
	path := "/llm-providers/" + id
	req := httptest.NewRequest(http.MethodGet, path+"/edit", nil)
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	s.llmProviderEdit(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit status %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "gpt-4") || !strings.Contains(body, "cached-model") {
		t.Fatal("expected both manual and cached API models")
	}
	if !strings.Contains(body, `formaction="`+path+`/models/resync"`) {
		t.Fatal("expected a manual sync button")
	}
	if strings.Contains(body, "sk-test") {
		t.Fatal("api key leaked")
	}

	form := url.Values{
		"name":         {"P"},
		"provider_key": {"openai"},
		"kind":         {"custom"},
		"api_base_url": {srv.URL + "/fixed/v1"},
		"protocol":     {"openai"},
		"enabled":      {"on"},
		"api_key":      {""},
	}
	req = httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", id)
	rec = httptest.NewRecorder()
	s.llmProviderUpdate(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/llm-providers?flash=updated" {
		t.Fatalf("save returned %d redirect %q", rec.Code, rec.Header().Get("Location"))
	}
	updated, err := st.GetLLMProvider(ctx, pid)
	if err != nil || updated.APIBaseURL != form.Get("api_base_url") {
		t.Fatalf("updated URL %q, err %v", updated.APIBaseURL, err)
	}
	if key, err := st.LLMProviderAPIKey(ctx, pid); err != nil || key != "sk-test" {
		t.Fatalf("stored API key was not preserved, err %v", err)
	}
}

func TestLLMProviderModelsResync(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/rm.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Error("expected model discovery with the stored key")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": "gpt-3.5-turbo"}},
		})
	}))
	t.Cleanup(srv.Close)

	pid, err := st.CreateLLMProvider(ctx, store.LLMProvider{
		Name: "Stored", ProviderKey: "openai", Kind: "custom",
		APIBaseURL: srv.URL + "/v1", Protocol: "openai", Enabled: true,
	}, "sk-test")
	if err != nil {
		t.Fatal(err)
	}

	s := &Server{store: st}
	form := url.Values{
		"name":         {""},
		"provider_key": {""},
		"kind":         {"custom"},
		"api_base_url": {srv.URL + "/v1"},
		"protocol":     {"openai"},
		"api_key":      {""},
	}
	req := httptest.NewRequest(http.MethodPost, "/llm-providers/"+strconv.FormatInt(pid, 10)+"/models/resync", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", strconv.FormatInt(pid, 10))
	rec := httptest.NewRecorder()
	s.llmProviderModelsResync(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "gpt-3.5-turbo") || !strings.Contains(body, "New!!") {
		t.Fatalf("expected synced model: %s", body)
	}
}

func TestLLMProviderEditSyncSkippedWithoutURL(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/rm.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()

	pid, err := st.CreateLLMProvider(ctx, store.LLMProvider{
		Name: "P", ProviderKey: "anthropic", Kind: "builtin", Enabled: true,
	}, "sk")
	if err != nil {
		t.Fatal(err)
	}

	s := &Server{store: st}
	req := httptest.NewRequest(http.MethodGet, "/llm-providers/"+strconv.FormatInt(pid, 10)+"/edit", nil)
	req.SetPathValue("id", strconv.FormatInt(pid, 10))
	rec := httptest.NewRecorder()
	s.llmProviderEdit(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, s.page(req, "page.edit_llm_provider").L.T("llm.sync_unavailable_hint")) {
		t.Fatalf("expected sync unavailable hint: %s", body)
	}
}

func TestParseLLMProviderConnectionFormSkipsNameValidation(t *testing.T) {
	form := url.Values{
		"kind":         {"custom"},
		"api_base_url": {"https://example/v1"},
		"protocol":     {"openai"},
	}
	req := httptest.NewRequest(http.MethodPost, "/llm-providers/1/models/resync", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	p, _, err := parseLLMProviderConnectionForm(req)
	if err != nil {
		t.Fatal(err)
	}
	if p.APIBaseURL != "https://example/v1" || p.Name != "" || p.ProviderKey != "" {
		t.Fatalf("got %#v", p)
	}
}

func TestLLMProviderModelsResyncAllowsEmptyName(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/rm.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": "gpt-3.5-turbo"}},
		})
	}))
	t.Cleanup(srv.Close)

	pid, err := st.CreateLLMProvider(ctx, store.LLMProvider{
		Name: "Stored", ProviderKey: "openai", Kind: "custom",
		APIBaseURL: srv.URL + "/v1", Protocol: "openai", Enabled: true,
	}, "sk-test")
	if err != nil {
		t.Fatal(err)
	}

	s := &Server{store: st}
	form := url.Values{
		"name":         {""},
		"provider_key": {""},
		"kind":         {"custom"},
		"api_base_url": {srv.URL + "/v1"},
		"protocol":     {"openai"},
		"api_key":      {"sk-test"},
	}
	req := httptest.NewRequest(http.MethodPost, "/llm-providers/"+strconv.FormatInt(pid, 10)+"/models/resync", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", strconv.FormatInt(pid, 10))
	rec := httptest.NewRecorder()
	s.llmProviderModelsResync(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "名前") && strings.Contains(body, "flash error") {
		t.Fatalf("name validation should not block resync: %s", body)
	}
	if !strings.Contains(body, "gpt-3.5-turbo") {
		t.Fatalf("expected resync success: %s", body)
	}
}
