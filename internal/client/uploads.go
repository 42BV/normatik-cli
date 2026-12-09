package client

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"

	"github.com/42BV/normatik-cli/internal/localfile"
)

// UploadAttachment uploads a file as a page attachment (multipart/form-data,
// part name "file") — POST /public/v1/pages/{pageId}/file-attachments.
func (c *Client) UploadAttachment(ctx context.Context, pageID int64, filePath string) ([]byte, *APIError) {
	payload, contentType, err := multipartFile(filePath)
	if err != nil {
		return nil, &APIError{Transport: err}
	}
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.UploadFileAttachmentWithBody(ctx, pageID, contentType, bytes.NewReader(payload))
	})
}

// UploadPageImage uploads a file as a page image — POST /public/v1/pages/{pageId}/images.
func (c *Client) UploadPageImage(ctx context.Context, pageID int64, filePath string) ([]byte, *APIError) {
	payload, contentType, err := multipartFile(filePath)
	if err != nil {
		return nil, &APIError{Transport: err}
	}
	return c.DoRaw(func() (*http.Response, error) {
		return c.api.UploadImageWithBody(ctx, pageID, contentType, bytes.NewReader(payload))
	})
}

// maxUploadBytes is a client-side sanity cap on upload size (aligned with the
// server's 50 MB attachment limit) so a special or oversized file cannot force
// the CLI to buffer unbounded data (NORMATIK-21, CWE-400).
const maxUploadBytes int64 = 50 << 20

// multipartFile builds a multipart/form-data body with a single "file" part
// (the field the upload endpoints expect) and returns the complete bytes plus
// the content-type header (with the generated boundary). Callers wrap the
// bytes in a fresh bytes.NewReader per HTTP attempt so a 429 retry resends
// the same full body.
//
// NORMATIK-21 (CWE-367/CWE-400/CWE-59): the file is opened no-follow and validated as a
// regular file on the OPENED descriptor (localfile.Open closes the check/open TOCTOU
// window), size-capped BEFORE any bytes are read, then copied into the multipart buffer.
func multipartFile(path string) ([]byte, string, error) {
	return multipartFileWithContentType(path, "")
}

// multipartFileWithContentType preserves an explicitly supplied media type
// during a transfer; an empty value keeps the existing extension inference.
func multipartFileWithContentType(path, contentType string) ([]byte, string, error) {
	f, info, err := localfile.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = f.Close() }()
	if info.Size() > maxUploadBytes {
		return nil, "", fmt.Errorf("%s is %d bytes, which exceeds the %d-byte upload limit", path, info.Size(), maxUploadBytes)
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	// Set the part's Content-Type from the extension so image uploads pass the
	// server's image-type validation (default would be application/octet-stream).
	// mime.TypeByExtension includes a charset parameter for some types (e.g.
	// "text/plain; charset=utf-8" for .txt, "text/csv; charset=utf-8" for
	// .csv); the server compares against its allowlist with a full-string
	// Set.contains, so the parameter made every .txt/.csv upload fail with
	// UNSUPPORTED_TYPE (NORM-knxilyrm). ParseMediaType strips it down to the
	// bare media type; an unknown extension (empty ct, ParseMediaType errors
	// on "") falls through to the existing application/octet-stream default.
	ct := contentType
	if ct == "" {
		ct = mime.TypeByExtension(filepath.Ext(path))
	}
	if mediaType, _, err := mime.ParseMediaType(ct); err == nil {
		ct = mediaType
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	h := textproto.MIMEHeader{}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(filepath.Base(path))
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, escaped))
	h.Set("Content-Type", ct)
	part, err := w.CreatePart(h)
	if err != nil {
		return nil, "", err
	}
	// Stream the file straight into the part (no full-file []byte first). The
	// LimitReader is a belt-and-braces guard against growth between fstat and read.
	if _, err := io.Copy(part, io.LimitReader(f, maxUploadBytes)); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}
