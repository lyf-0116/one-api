package openai

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/songquanpeng/one-api/relay/relaymode"
)

type retrySafetyCloseErrorBody struct {
	reader io.Reader
}

func (b *retrySafetyCloseErrorBody) Read(p []byte) (int, error) {
	return b.reader.Read(p)
}

func (b *retrySafetyCloseErrorBody) Close() error {
	return errors.New("close failed")
}

func TestRetrySafetyStreamHandlerMarksCloseFailureAsCommitted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	writer := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(writer)
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	body := "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body: &retrySafetyCloseErrorBody{
			reader: strings.NewReader(body),
		},
	}

	bizErr, _, _ := StreamHandler(context, resp, relaymode.ChatCompletions)
	if bizErr == nil {
		t.Fatal("expected the close failure to be reported")
	}
	if !bizErr.Committed {
		t.Fatal("expected a streamed response to be marked as committed")
	}
	if !context.Writer.Written() {
		t.Fatal("expected the stream to have written to the downstream writer")
	}
}
