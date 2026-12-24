package handler

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	httpV1proto "github.com/roadrunner-server/api-go/v6/http/v1"
	"github.com/roadrunner-server/pool/v2/payload"
)

// newPSRRequest builds the *Request that request() fills in. ServeHTTP normally
// takes it from a sync.Pool with these two maps already allocated.
func newPSRRequest(r *http.Request) *Request {
	return &Request{
		Method:  r.Method,
		Header:  r.Header,
		Cookies: make(map[string]string),
	}
}

// multipartBody returns an encoded multipart body together with its content type.
func multipartBody(t *testing.T, field, filename, content string) (string, string) {
	t.Helper()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	fw, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err = w.WriteField("field", "value"); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.String(), w.FormDataContentType()
}

func TestContentType_MethodAndHeaderTable(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		contentType string
		want        int
	}{
		{"HEAD ignores the content type", http.MethodHead, "application/json", contentNone},
		{"OPTIONS ignores the content type", http.MethodOptions, "multipart/form-data; boundary=x", contentNone},
		{"urlencoded with charset parameter", http.MethodPost, "application/x-www-form-urlencoded; charset=utf-8", contentURLEncoded},
		{"multipart with boundary", http.MethodPost, "multipart/form-data; boundary=x", contentMultipart},
		{"json falls back to stream", http.MethodPost, "application/json", contentStream},
		{"missing content type falls back to stream", http.MethodPost, "", contentStream},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hdr := http.Header{}
			if tt.contentType != "" {
				hdr.Set("Content-Type", tt.contentType)
			}

			req := &Request{Method: tt.method, Header: hdr}
			if got := req.contentType(); got != tt.want {
				t.Errorf("contentType() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRequest_RawBody_URLEncodedStaysUnparsed(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("a=1&b=2"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	req := newPSRRequest(r)
	if err := request(r, req, 0, 0, true); err != nil {
		t.Fatal(err)
	}

	body, ok := req.body.([]byte)
	if !ok {
		t.Fatalf("body is %T, want []byte", req.body)
	}
	if string(body) != "a=1&b=2" {
		t.Errorf("body = %q, want %q", body, "a=1&b=2")
	}
	if req.Parsed {
		t.Error("Parsed is true, raw body must stay unparsed")
	}
}

func TestRequest_RawBody_MultipartKeepsEnvelopeAndSkipsUploads(t *testing.T) {
	raw, ct := multipartBody(t, "file", "upload.txt", "content")

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(raw))
	r.Header.Set("Content-Type", ct)

	req := newPSRRequest(r)
	if err := request(r, req, 0, 0, true); err != nil {
		t.Fatal(err)
	}

	body, ok := req.body.([]byte)
	if !ok {
		t.Fatalf("body is %T, want []byte", req.body)
	}
	if string(body) != raw {
		t.Error("body differs from the raw multipart envelope")
	}
	if req.Uploads != nil {
		t.Error("Uploads is set, raw body must not trigger upload parsing")
	}
	if req.Parsed {
		t.Error("Parsed is true, raw body must stay unparsed")
	}
}

func TestRequest_HeadWithBody_ReadsNothing(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodHead, "/", strings.NewReader("ignored"))
	r.Header.Set("Content-Type", "application/json")

	req := newPSRRequest(r)
	if err := request(r, req, 0, 0, false); err != nil {
		t.Fatal(err)
	}

	if req.body != nil {
		t.Errorf("body = %v, want nil", req.body)
	}
	if req.Parsed {
		t.Error("Parsed is true, contentNone returns before parsing")
	}
}

func TestRequest_CookiesUnescapedAndBadEscapeDropped(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.Header.Add("Cookie", "a=b%20c; d=e; bad=%zz")

	req := newPSRRequest(r)
	if err := request(r, req, 0, 0, false); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{"a": "b c", "d": "e"}
	if len(req.Cookies) != len(want) {
		t.Fatalf("Cookies = %v, want %v", req.Cookies, want)
	}
	for k, v := range want {
		if req.Cookies[k] != v {
			t.Errorf("Cookies[%q] = %q, want %q", k, req.Cookies[k], v)
		}
	}
}

func TestRequest_URLEncodedInvalidEscape_ReturnsParseFormError(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("%zz=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	req := newPSRRequest(r)
	err := request(r, req, 0, 0, false)
	if err == nil {
		t.Fatal("expected an error from ParseForm")
	}
	if !strings.Contains(err.Error(), "invalid URL escape") {
		t.Errorf("error = %v, want an invalid URL escape error", err)
	}
}

func TestRequest_URLEncodedConflictingKeys_ReturnsTreeError(t *testing.T) {
	// "a" as a scalar and "a[b]" as a branch cannot coexist in the same tree.
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("a=1&a[b]=2"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	req := newPSRRequest(r)
	err := request(r, req, 0, 0, false)
	if err == nil {
		t.Fatal("expected an error from parsePostForm")
	}
	if !strings.Contains(err.Error(), "invalid multiple values") {
		t.Errorf("error = %v, want an invalid multiple values error", err)
	}
}

func TestRequest_MultipartParsed_FillsUploadsAndTree(t *testing.T) {
	raw, ct := multipartBody(t, "file", "upload.txt", "content")

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(raw))
	r.Header.Set("Content-Type", ct)

	req := newPSRRequest(r)
	if err := request(r, req, 0, 0, false); err != nil {
		t.Fatal(err)
	}

	if req.Uploads == nil || len(req.Uploads.list) != 1 {
		t.Fatalf("Uploads = %v, want exactly one file", req.Uploads)
	}
	tree, ok := req.body.(dataTree)
	if !ok {
		t.Fatalf("body is %T, want dataTree", req.body)
	}
	if tree["field"] != "value" {
		t.Errorf("tree[field] = %v, want %q", tree["field"], "value")
	}
	if !req.Parsed {
		t.Error("Parsed is false, parsed multipart must set it")
	}
}

func multipartFieldsRequest(t *testing.T, fields [][2]string) *http.Request {
	t.Helper()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", &buf)
	r.Header.Set("Content-Type", w.FormDataContentType())
	return r
}

func TestRequest_FormKeysPreserveInternalSpaces(t *testing.T) {
	tests := []struct {
		name       string
		buildReq   func(t *testing.T) *http.Request
		wantTree   dataTree
		wantBody   string
		wantUpload string
	}{
		{
			name: "multipart scalar field preserves space",
			buildReq: func(t *testing.T) *http.Request {
				return multipartFieldsRequest(t, [][2]string{{"map[First Name]", "first_name"}})
			},
			wantTree:   dataTree{"map": dataTree{"First Name": "first_name"}},
			wantBody:   `{"map":{"First Name":"first_name"}}`,
			wantUpload: "{}",
		},
		{
			name: "multipart trimmed outer spaces and double internal space",
			buildReq: func(t *testing.T) *http.Request {
				return multipartFieldsRequest(t, [][2]string{
					{"map[ First Name ]", "trimmed"},
					{"map[First  Name]", "double"},
					{"first name", "flat"},
				})
			},
			wantTree: dataTree{
				"first name": "flat",
				"map": dataTree{
					"First Name":  "trimmed",
					"First  Name": "double",
				},
			},
			wantBody:   `{"first name":"flat","map":{"First  Name":"double","First Name":"trimmed"}}`,
			wantUpload: "{}",
		},
		{
			name: "multipart array push preserves space in parent key",
			buildReq: func(t *testing.T) *http.Request {
				return multipartFieldsRequest(t, [][2]string{
					{"map[First Name][]", "a"},
					{"map[First Name][]", "b"},
				})
			},
			wantTree:   dataTree{"map": dataTree{"First Name": []string{"a", "b"}}},
			wantBody:   `{"map":{"First Name":["a","b"]}}`,
			wantUpload: "{}",
		},
		{
			name: "multipart file upload preserves space in key",
			buildReq: func(t *testing.T) *http.Request {
				raw, ct := multipartBody(t, "files[First Name]", "doc.txt", "hello")
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(raw))
				r.Header.Set("Content-Type", ct)
				return r
			},
			wantTree: dataTree{"field": "value"},
			wantBody: `{"field":"value"}`,
			// request() does not call req.Open(), so size remains 0 here.
			wantUpload: `{"files":{"First Name":{"name":"doc.txt","mime":"application/octet-stream","size":0,"error":0,"tmpName":""}}}`,
		},
		{
			name: "multipart file upload trims outer spaces in key",
			buildReq: func(t *testing.T) *http.Request {
				raw, ct := multipartBody(t, "files[ First Name ]", "doc.txt", "hello")
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(raw))
				r.Header.Set("Content-Type", ct)
				return r
			},
			wantTree:   dataTree{"field": "value"},
			wantBody:   `{"field":"value"}`,
			wantUpload: `{"files":{"First Name":{"name":"doc.txt","mime":"application/octet-stream","size":0,"error":0,"tmpName":""}}}`,
		},
		{
			name: "multipart file upload array preserves space in parent key",
			buildReq: func(t *testing.T) *http.Request {
				raw, ct := multipartBody(t, "files[First Name][]", "doc.txt", "hello")
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(raw))
				r.Header.Set("Content-Type", ct)
				return r
			},
			wantTree:   dataTree{"field": "value"},
			wantBody:   `{"field":"value"}`,
			wantUpload: `{"files":{"First Name":[{"name":"doc.txt","mime":"application/octet-stream","size":0,"error":0,"tmpName":""}]}}`,
		},
		{
			name: "urlencoded form with plus-encoded space preserves space",
			buildReq: func(t *testing.T) *http.Request {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("map[First+Name]=first_name"))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			},
			wantTree: dataTree{"map": dataTree{"First Name": "first_name"}},
			wantBody: `{"map":{"First Name":"first_name"}}`,
		},
		{
			name: "urlencoded form with percent-encoded space preserves space",
			buildReq: func(t *testing.T) *http.Request {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("map[First%20Name]=first_name"))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			},
			wantTree: dataTree{"map": dataTree{"First Name": "first_name"}},
			wantBody: `{"map":{"First Name":"first_name"}}`,
		},
		{
			name: "urlencoded invalid UTF-8 keys normalize to replacement rune",
			buildReq: func(t *testing.T) *http.Request {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("%FF[first]=Alice&%FE[last]=Smith"))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			},
			wantTree: dataTree{"\uFFFD": dataTree{"first": "Alice", "last": "Smith"}},
			wantBody: "{\"\uFFFD\":{\"first\":\"Alice\",\"last\":\"Smith\"}}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.buildReq(t)
			req := newPSRRequest(r)
			if err := request(r, req, 0, 0, false); err != nil {
				t.Fatalf("request() error = %v", err)
			}

			tree, ok := req.body.(dataTree)
			if !ok {
				t.Fatalf("body is %T, want dataTree", req.body)
			}
			if diff := cmp.Diff(tt.wantTree, tree); diff != "" {
				t.Errorf("dataTree mismatch (-want +got):\n%s", diff)
			}

			pld := &payload.Payload{}
			protoReq := &httpV1proto.Request{}
			if err := req.Payload(pld, false, protoReq); err != nil {
				t.Fatalf("Payload() error = %v", err)
			}
			if string(pld.Body) != tt.wantBody {
				t.Errorf("Body = %q, want %q", pld.Body, tt.wantBody)
			}
			if string(protoReq.GetUploads()) != tt.wantUpload {
				t.Errorf("Uploads JSON = %q, want %q", protoReq.GetUploads(), tt.wantUpload)
			}
		})
	}
}

func TestRequest_SpacedKeyAndUTF8Conflicts(t *testing.T) {
	tests := []struct {
		name     string
		buildReq func(t *testing.T) *http.Request
		wantErr  string
	}{
		{
			name: "multipart trimmed spaced keys conflict",
			buildReq: func(t *testing.T) *http.Request {
				return multipartFieldsRequest(t, [][2]string{
					{"map[First Name]", "1"},
					{"map[ First Name ][sub]", "2"},
				})
			},
			wantErr: "invalid multiple values to key 'First Name' in tree",
		},
		{
			name: "urlencoded plus and percent spaces conflict",
			buildReq: func(t *testing.T) *http.Request {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("map[First+Name]=1&map[First%20Name][sub]=2"))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			},
			wantErr: "invalid multiple values to key 'First Name' in tree",
		},
		{
			name: "multipart upload trimmed spaced keys conflict",
			buildReq: func(t *testing.T) *http.Request {
				var buf bytes.Buffer
				w := multipart.NewWriter(&buf)
				for _, field := range []string{"files[First Name]", "files[ First Name ][sub]"} {
					fw, err := w.CreateFormFile(field, "doc.txt")
					if err != nil {
						t.Fatal(err)
					}
					if _, err = fw.Write([]byte("x")); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}

				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", &buf)
				r.Header.Set("Content-Type", w.FormDataContentType())
				return r
			},
			wantErr: "invalid multiple values to key 'First Name' in tree",
		},
		{
			name: "urlencoded distinct invalid UTF-8 keys collide after replacement",
			buildReq: func(t *testing.T) *http.Request {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("%FE=1&%FF[b]=2"))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			},
			wantErr: "invalid multiple values to key '\uFFFD' in tree",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.buildReq(t)
			req := newPSRRequest(r)
			err := request(r, req, 0, 0, false)
			if err == nil {
				t.Fatalf("request() error = nil, want containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("request() error = %q, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestPayload_RawBodyNil_LeavesBodyUntouched(t *testing.T) {
	req := &Request{}
	pld := &payload.Payload{}

	if err := req.Payload(pld, true, &httpV1proto.Request{Method: http.MethodPost}); err != nil {
		t.Fatal(err)
	}
	if pld.Body != nil {
		t.Errorf("Body = %q, want nil", pld.Body)
	}
	if len(pld.Context) == 0 {
		t.Error("Context is empty, the proto request must always be marshaled")
	}
}

func TestPayload_RawBodyBytes_CopiedAsIs(t *testing.T) {
	req := &Request{body: []byte("a=1&b=2")}
	pld := &payload.Payload{}

	if err := req.Payload(pld, true, &httpV1proto.Request{}); err != nil {
		t.Fatal(err)
	}
	if string(pld.Body) != "a=1&b=2" {
		t.Errorf("Body = %q, want %q", pld.Body, "a=1&b=2")
	}
}

func TestPayload_ParsedTree_MarshaledToJSON(t *testing.T) {
	req := &Request{Parsed: true, body: dataTree{"k": "v"}}
	pld := &payload.Payload{}

	if err := req.Payload(pld, false, &httpV1proto.Request{}); err != nil {
		t.Fatal(err)
	}
	if string(pld.Body) != `{"k":"v"}` {
		t.Errorf("Body = %q, want %q", pld.Body, `{"k":"v"}`)
	}
}

func TestPayload_ParsedEmptyTree_LeavesBodyUntouched(t *testing.T) {
	req := &Request{Parsed: true, body: dataTree{}}
	pld := &payload.Payload{}

	if err := req.Payload(pld, false, &httpV1proto.Request{}); err != nil {
		t.Fatal(err)
	}
	if pld.Body != nil {
		t.Errorf("Body = %q, want nil", pld.Body)
	}
}

func TestPayload_UnparsedBytes_CopiedAsIs(t *testing.T) {
	req := &Request{body: []byte(`{"k":"v"}`)}
	pld := &payload.Payload{}

	if err := req.Payload(pld, false, &httpV1proto.Request{}); err != nil {
		t.Fatal(err)
	}
	if string(pld.Body) != `{"k":"v"}` {
		t.Errorf("Body = %q, want %q", pld.Body, `{"k":"v"}`)
	}
}

func TestPayload_UnknownBodyType_ReturnsError(t *testing.T) {
	tests := []struct {
		name   string
		parsed bool
	}{
		{"parsed", true},
		{"unparsed", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &Request{Parsed: tt.parsed, body: 42}
			pld := &payload.Payload{}

			err := req.Payload(pld, false, &httpV1proto.Request{})
			if err == nil {
				t.Fatal("expected an unknown body type error")
			}
			if !strings.Contains(err.Error(), "unknown body type") {
				t.Errorf("error = %v, want an unknown body type error", err)
			}
		})
	}
}

func TestPayload_Uploads_MarshaledIntoProtoRequest(t *testing.T) {
	req := &Request{Uploads: &Uploads{tree: fileTree{"f": &FileUpload{Name: "x.txt"}}}}
	protoReq := &httpV1proto.Request{}

	if err := req.Payload(&payload.Payload{}, false, protoReq); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(protoReq.GetUploads(), []byte("x.txt")) {
		t.Errorf("Uploads = %q, want the serialized file name", protoReq.GetUploads())
	}
}

func TestPackDataTree_EmptyTreeWritesNothing(t *testing.T) {
	pld := &payload.Payload{}

	if err := packDataTree(dataTree{}, pld); err != nil {
		t.Fatal(err)
	}
	if pld.Body != nil {
		t.Errorf("Body = %q, want nil", pld.Body)
	}
}

func TestPayloadJSON(t *testing.T) {
	tests := []struct {
		name        string
		request     Request
		wantBody    string
		wantUploads string
	}{
		{
			name:     "form text",
			request:  Request{Parsed: true, body: dataTree{"field": "<value>"}},
			wantBody: `{"field":"\u003cvalue\u003e"}`,
		},
		{
			name:     "nested form",
			request:  Request{Parsed: true, body: dataTree{"field": dataTree{"nested": []string{"one", "two"}}}},
			wantBody: `{"field":{"nested":["one","two"]}}`,
		},
		{
			// invalid UTF-8 is replaced with U+FFFD, as encoding/json v1 did
			name:     "invalid UTF-8 in form value",
			request:  Request{Parsed: true, body: dataTree{"field": "\xff"}},
			wantBody: "{\"field\":\"\uFFFD\"}",
		},
		{
			name:        "upload name",
			request:     Request{Uploads: &Uploads{tree: fileTree{"file": &FileUpload{Name: "<file>.txt"}}}},
			wantUploads: `{"file":{"name":"\u003cfile\u003e.txt","mime":"","size":0,"error":0,"tmpName":""}}`,
		},
		{
			name:        "invalid UTF-8 in upload name",
			request:     Request{Uploads: &Uploads{tree: fileTree{"file": &FileUpload{Name: "\xff.txt"}}}},
			wantUploads: "{\"file\":{\"name\":\"\uFFFD.txt\",\"mime\":\"\",\"size\":0,\"error\":0,\"tmpName\":\"\"}}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pld := &payload.Payload{}
			protoReq := &httpV1proto.Request{}
			if err := tt.request.Payload(pld, false, protoReq); err != nil {
				t.Fatalf("Payload() error = %v", err)
			}
			if string(pld.Body) != tt.wantBody {
				t.Errorf("Body = %q, want %q", pld.Body, tt.wantBody)
			}
			if string(protoReq.GetUploads()) != tt.wantUploads {
				t.Errorf("Uploads = %q, want %q", protoReq.GetUploads(), tt.wantUploads)
			}
		})
	}
}

func TestPayloadJSON_DeterministicKeyOrder(t *testing.T) {
	const (
		formInput        = "items[0][a]=x0&items[0][b]=y0&items[1][a]=x1&items[1][b]=y1&items[2][a]=x2&items[2][b]=y2&items[3][a]=x3&items[3][b]=y3&items[4][a]=x4&items[4][b]=y4&items[5][a]=x5&items[5][b]=y5"
		wantItemsBody    = `{"items":{"0":{"a":"x0","b":"y0"},"1":{"a":"x1","b":"y1"},"2":{"a":"x2","b":"y2"},"3":{"a":"x3","b":"y3"},"4":{"a":"x4","b":"y4"},"5":{"a":"x5","b":"y5"}}}`
		wantFilesUploads = `{"files":{"0":{"name":"a.txt","mime":"","size":0,"error":0,"tmpName":""},"1":{"name":"b.txt","mime":"","size":0,"error":0,"tmpName":""},"2":{"name":"c.txt","mime":"","size":0,"error":0,"tmpName":""},"3":{"name":"d.txt","mime":"","size":0,"error":0,"tmpName":""},"4":{"name":"e.txt","mime":"","size":0,"error":0,"tmpName":""},"5":{"name":"f.txt","mime":"","size":0,"error":0,"tmpName":""}}}`
	)

	tests := []struct {
		name        string
		buildReq    func(t *testing.T) *Request
		wantBody    string
		wantUploads string
	}{
		{
			name: "form data tree",
			buildReq: func(*testing.T) *Request {
				return &Request{
					Parsed: true,
					body: dataTree{
						"items": dataTree{
							"0": dataTree{"a": "x0", "b": "y0"},
							"1": dataTree{"a": "x1", "b": "y1"},
							"2": dataTree{"a": "x2", "b": "y2"},
							"3": dataTree{"a": "x3", "b": "y3"},
							"4": dataTree{"a": "x4", "b": "y4"},
							"5": dataTree{"a": "x5", "b": "y5"},
						},
					},
				}
			},
			wantBody: wantItemsBody,
		},
		{
			name: "parsed urlencoded form",
			buildReq: func(t *testing.T) *Request {
				t.Helper()

				r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://example.com/", strings.NewReader(formInput))
				if err != nil {
					t.Fatal(err)
				}
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

				req := newPSRRequest(r)
				if err := request(r, req, 0, 0, false); err != nil {
					t.Fatal(err)
				}

				return req
			},
			wantBody: wantItemsBody,
		},
		{
			name: "uploads tree",
			buildReq: func(*testing.T) *Request {
				return &Request{
					Uploads: &Uploads{
						tree: fileTree{
							"files": fileTree{
								"0": &FileUpload{Name: "a.txt"},
								"1": &FileUpload{Name: "b.txt"},
								"2": &FileUpload{Name: "c.txt"},
								"3": &FileUpload{Name: "d.txt"},
								"4": &FileUpload{Name: "e.txt"},
								"5": &FileUpload{Name: "f.txt"},
							},
						},
					},
				}
			},
			wantUploads: wantFilesUploads,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i := range 20 {
				req := tt.buildReq(t)
				pld := &payload.Payload{}
				protoReq := &httpV1proto.Request{}

				if err := req.Payload(pld, false, protoReq); err != nil {
					t.Fatalf("iteration %d: Payload() error = %v", i, err)
				}
				if string(pld.Body) != tt.wantBody {
					t.Fatalf("iteration %d: Body = %q, want %q", i, pld.Body, tt.wantBody)
				}
				if string(protoReq.GetUploads()) != tt.wantUploads {
					t.Fatalf("iteration %d: Uploads = %q, want %q", i, protoReq.GetUploads(), tt.wantUploads)
				}
			}
		})
	}
}
