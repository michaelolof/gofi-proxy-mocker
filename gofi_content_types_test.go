package mock

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/michaelolof/gofi"
)

type formBindSchema struct {
	Request struct {
		Header struct {
			ContentType string `json:"content-type" validate:"required" default:"application/x-www-form-urlencoded"`
		} `validate:"required"`
		Body struct {
			Name  string `json:"name" validate:"required"`
			Count int    `json:"count" validate:"required"`
		} `validate:"required"`
	}
	Created gofiTestOK
}

func TestGofi_FormUrlEncodedBodyBinding(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/form", POST(formBindSchema{}, func(m *Method[formBindSchema]) {
		m.Case("count-7").When(func(s *formBindSchema) bool {
			return s.Request.Body.Name == "Grace" && s.Request.Body.Count == 7
		}).Reply(http.StatusCreated, gofiTestOK{Body: struct {
			Source string `json:"source"`
		}{Source: "form"}})
	})))

	resp, err := s.router.Test(gofi.TestOptions{
		Method:  http.MethodPost,
		Path:    "/form",
		Headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		Body:    strings.NewReader("name=Grace&count=7"),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(resp.Body), `"source":"form"`) {
		t.Fatalf("want form-bound response, got %d: %s", resp.StatusCode, resp.Body)
	}
}

type multipartBindSchema struct {
	Request struct {
		Header struct {
			ContentType string `json:"content-type" validate:"required" default:"multipart/form-data"`
		} `validate:"required"`
		Body struct {
			Description string                `json:"description" validate:"required"`
			File        *multipart.FileHeader `json:"file" validate:"required"`
		} `validate:"required"`
	}
	Ok gofiTestOK
}

func TestGofi_MultipartBodyBinding(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/upload", POST(multipartBindSchema{}, func(m *Method[multipartBindSchema]) {
		m.Case("file-present").When(func(s *multipartBindSchema) bool {
			return s.Request.Body.Description == "passport upload" && s.Request.Body.File != nil && s.Request.Body.File.Filename == "passport.pdf"
		}).Reply(http.StatusOK, gofiTestOK{Body: struct {
			Source string `json:"source"`
		}{Source: "multipart"}})
	})))

	body, contentType := buildMultipartFixture(t, map[string]string{"description": "passport upload"}, "file", "passport.pdf", []byte("fake-pdf-content"))
	resp, err := s.router.Test(gofi.TestOptions{
		Method:  http.MethodPost,
		Path:    "/upload",
		Headers: map[string]string{"Content-Type": contentType},
		Body:    bytes.NewReader(body),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"source":"multipart"`) {
		t.Fatalf("want multipart-bound response, got %d: %s", resp.StatusCode, resp.Body)
	}
}

type compatVendorType struct{ val string }

func (s *compatVendorType) Val() string { return s.val }

func (u compatVendorType) MarshalJSON() ([]byte, error) { return []byte(strconv.Quote(u.val)), nil }

func (s *compatVendorType) UnmarshalJSON(data []byte) error {
	v, err := strconv.Unquote(string(data))
	if err == nil {
		s.val = v
		return nil
	}
	s.val = string(data)
	return nil
}

type compatVendorSpec struct{}

func (*compatVendorSpec) SpecID() string { return "custom" }
func (*compatVendorSpec) Type() string   { return "string" }
func (*compatVendorSpec) Format() string { return "string" }
func (*compatVendorSpec) Decode(val any) (any, error) {
	if v, ok := val.(string); ok {
		return compatVendorType{val: v}, nil
	}
	return nil, errors.New("unable to decode custom vendor")
}
func (*compatVendorSpec) Encode(val any) (string, error) {
	if v, ok := val.(compatVendorType); ok {
		return v.val, nil
	}
	return "", errors.New("unable to encode custom vendor")
}

type customSpecFormSchema struct {
	Request struct {
		Header struct {
			ContentType string `json:"content-type" validate:"required" default:"application/x-www-form-urlencoded"`
		} `validate:"required"`
		Body struct {
			Custom compatVendorType `json:"custom" validate:"required" spec:"custom"`
		} `validate:"required"`
	}
	Ok gofiTestOK
}

func TestGofi_CustomSpecFormBodyBindingWhenMountedOnPreparedRouter(t *testing.T) {
	s := newTestServer(t, Config{}, Route("/custom", POST(customSpecFormSchema{}, func(m *Method[customSpecFormSchema]) {
		m.Case("custom-form").When(func(s *customSpecFormSchema) bool {
			return s.Request.Body.Custom.Val() == "form-value"
		}).Reply(http.StatusOK, gofiTestOK{Body: struct {
			Source string `json:"source"`
		}{Source: "custom-form"}})
	})))

	host := gofi.NewRouter()
	host.RegisterSpec(&compatVendorSpec{})
	if err := s.Mount(host); err != nil {
		t.Fatalf("Mount: %v", err)
	}

	resp, err := host.Test(gofi.TestOptions{
		Method:  http.MethodPost,
		Path:    "/custom",
		Headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		Body:    strings.NewReader("custom=form-value"),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"source":"custom-form"`) {
		t.Fatalf("want mounted custom-spec form response, got %d: %s", resp.StatusCode, resp.Body)
	}
}

func buildMultipartFixture(t *testing.T, fields map[string]string, fileField string, filename string, content []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for k, v := range fields {
		part, err := writer.CreateFormField(k)
		if err != nil {
			t.Fatalf("CreateFormField(%s): %v", k, err)
		}
		if _, err := part.Write([]byte(v)); err != nil {
			t.Fatalf("write form field %s: %v", k, err)
		}
	}
	part, err := writer.CreateFormFile(fileField, filename)
	if err != nil {
		t.Fatalf("CreateFormFile(%s): %v", fileField, err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write multipart file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close multipart writer: %v", err)
	}
	return buf.Bytes(), writer.FormDataContentType()
}
