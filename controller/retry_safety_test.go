package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/songquanpeng/one-api/common/ctxkey"
	relaymodel "github.com/songquanpeng/one-api/relay/model"
)

func newRetrySafetyTestContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	writer := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(writer)
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return context
}

func TestRetrySafetyFailureClassification(t *testing.T) {
	context := newRetrySafetyTestContext()
	testCases := []struct {
		name       string
		statusCode int
		want       bool
	}{
		{name: "unauthorized is channel-specific", statusCode: http.StatusUnauthorized, want: true},
		{name: "forbidden is channel-specific", statusCode: http.StatusForbidden, want: true},
		{name: "model not found is channel-specific", statusCode: http.StatusNotFound, want: true},
		{name: "rate limited is retryable", statusCode: http.StatusTooManyRequests, want: true},
		{name: "upstream failure is retryable", statusCode: http.StatusBadGateway, want: true},
		{name: "bad request is request-specific", statusCode: http.StatusBadRequest, want: false},
		{name: "conflict is request-specific", statusCode: http.StatusConflict, want: false},
		{name: "success is never retried", statusCode: http.StatusOK, want: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := shouldRetry(context, testCase.statusCode); got != testCase.want {
				t.Fatalf("shouldRetry(%d) = %v, want %v", testCase.statusCode, got, testCase.want)
			}
		})
	}
}

func TestRetrySafetyRejectsCommittedFailure(t *testing.T) {
	context := newRetrySafetyTestContext()
	bizErr := &relaymodel.ErrorWithStatusCode{
		StatusCode: http.StatusInternalServerError,
		Committed:  true,
	}
	if shouldRetry(context, bizErr) {
		t.Fatal("a committed failure must not be retried")
	}
}

func TestRetrySafetyRejectsWrittenResponse(t *testing.T) {
	context := newRetrySafetyTestContext()
	if _, err := context.Writer.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	bizErr := &relaymodel.ErrorWithStatusCode{StatusCode: http.StatusBadGateway}
	if shouldRetry(context, bizErr) {
		t.Fatal("a failure after response bytes were written must not be retried")
	}
}

func TestRetrySafetyRejectsSpecificChannel(t *testing.T) {
	context := newRetrySafetyTestContext()
	context.Set(ctxkey.SpecificChannelId, "1")
	if shouldRetry(context, http.StatusInternalServerError) {
		t.Fatal("a pinned channel must not be retried")
	}
}
