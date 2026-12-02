package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/songquanpeng/one-api/common"
	"github.com/songquanpeng/one-api/common/config"
	"github.com/songquanpeng/one-api/common/ctxkey"
	"github.com/songquanpeng/one-api/common/helper"
	"github.com/songquanpeng/one-api/common/logger"
	"github.com/songquanpeng/one-api/middleware"
	dbmodel "github.com/songquanpeng/one-api/model"
	"github.com/songquanpeng/one-api/monitor"
	"github.com/songquanpeng/one-api/relay/controller"
	"github.com/songquanpeng/one-api/relay/model"
	"github.com/songquanpeng/one-api/relay/relaymode"
)

// https://platform.openai.com/docs/api-reference/chat

func relayHelper(c *gin.Context, relayMode int) *model.ErrorWithStatusCode {
	var err *model.ErrorWithStatusCode
	switch relayMode {
	case relaymode.ImagesGenerations:
		err = controller.RelayImageHelper(c, relayMode)
	case relaymode.AudioSpeech:
		fallthrough
	case relaymode.AudioTranslation:
		fallthrough
	case relaymode.AudioTranscription:
		err = controller.RelayAudioHelper(c, relayMode)
	case relaymode.Proxy:
		err = controller.RelayProxyHelper(c, relayMode)
	default:
		err = controller.RelayTextHelper(c)
	}
	return err
}

func Relay(c *gin.Context) {
	ctx := c.Request.Context()
	relayMode := relaymode.GetByPath(c.Request.URL.Path)
	if config.DebugEnabled {
		requestBody, _ := common.GetRequestBody(c)
		logger.Debugf(ctx, "request body: %s", string(requestBody))
	}
	channelId := c.GetInt(ctxkey.ChannelId)
	userId := c.GetInt(ctxkey.Id)
	bizErr := relayHelper(c, relayMode)
	if bizErr == nil {
		monitor.Emit(channelId, true)
		return
	}
	channelName := c.GetString(ctxkey.ChannelName)
	group := c.GetString(ctxkey.Group)
	originalModel := c.GetString(ctxkey.OriginalModel)
	committed := isResponseCommitted(c, bizErr)
	if committed {
		logger.Errorf(ctx, "relay error happened after response was committed, won't retry: %s", bizErr.Message)
	} else {
		go processChannelRelayError(ctx, userId, channelId, channelName, *bizErr)
	}
	requestId := c.GetString(helper.RequestIdKey)
	retryTimes := config.RetryTimes
	if committed || !shouldRetry(c, bizErr) {
		logger.Errorf(ctx, "relay error happened, status code is %d, won't retry in this case", bizErr.StatusCode)
		retryTimes = 0
	}
	excludedChannelIds := []int{channelId}
	excludedChannelIdSet := map[int]bool{channelId: true}
	for i := retryTimes; i > 0; i-- {
		// Exclusions make the selector prefer an untried channel in the current
		// priority tier and fall through to the next tier only when this tier is
		// exhausted.
		channel, err := dbmodel.CacheGetRandomSatisfiedChannel(group, originalModel, false, excludedChannelIds...)
		if err != nil {
			logger.Errorf(ctx, "CacheGetRandomSatisfiedChannel failed: %+v", err)
			break
		}
		logger.Infof(ctx, "using channel #%d to retry (remain times %d)", channel.Id, i)
		if excludedChannelIdSet[channel.Id] {
			continue
		}
		middleware.SetupContextForSelectedChannel(c, channel, originalModel)
		requestBody, err := common.GetRequestBody(c)
		c.Request.Body = io.NopCloser(bytes.NewBuffer(requestBody))
		bizErr = relayHelper(c, relayMode)
		if bizErr == nil {
			return
		}
		channelId := c.GetInt(ctxkey.ChannelId)
		channelName := c.GetString(ctxkey.ChannelName)
		committed = isResponseCommitted(c, bizErr)
		if committed {
			logger.Errorf(ctx, "relay error happened after response was committed, won't retry: %s", bizErr.Message)
			break
		}
		go processChannelRelayError(ctx, userId, channelId, channelName, *bizErr)
		if !shouldRetry(c, bizErr) {
			logger.Errorf(ctx, "relay error happened, status code is %d, won't retry in this case", bizErr.StatusCode)
			break
		}
		if !excludedChannelIdSet[channelId] {
			excludedChannelIdSet[channelId] = true
			excludedChannelIds = append(excludedChannelIds, channelId)
		}
	}
	if bizErr != nil && !isResponseCommitted(c, bizErr) {
		if bizErr.StatusCode == http.StatusTooManyRequests {
			bizErr.Error.Message = "当前分组上游负载已饱和，请稍后再试"
		}

		// BUG: bizErr is in race condition
		bizErr.Error.Message = helper.MessageWithRequestId(bizErr.Error.Message, requestId)
		c.JSON(bizErr.StatusCode, gin.H{
			"error": bizErr.Error,
		})
	}
}

func isResponseCommitted(c *gin.Context, err *model.ErrorWithStatusCode) bool {
	if err != nil && err.Committed {
		return true
	}
	// Adaptors that do not report the flag still get the same protection when
	// they have already flushed bytes through gin's response writer.
	return c.Writer.Written()
}

func relayErrorFrom(failure interface{}) *model.ErrorWithStatusCode {
	switch value := failure.(type) {
	case *model.ErrorWithStatusCode:
		return value
	case model.ErrorWithStatusCode:
		return &value
	case int:
		return &model.ErrorWithStatusCode{StatusCode: value}
	default:
		return nil
	}
}

func shouldRetry(c *gin.Context, failure interface{}) bool {
	if _, ok := c.Get(ctxkey.SpecificChannelId); ok {
		return false
	}
	bizErr := relayErrorFrom(failure)
	// A committed response cannot be replayed: another channel would append a
	// second answer to the same downstream response.
	if bizErr == nil || isResponseCommitted(c, bizErr) {
		return false
	}
	return isChannelAttributableFailure(bizErr)
}

// isChannelAttributableFailure separates channel failures from request
// failures. Request failures (bad payload, unsupported parameters, etc.) will
// repeat on every channel and must be returned to the caller instead.
func isChannelAttributableFailure(bizErr *model.ErrorWithStatusCode) bool {
	statusCode := bizErr.StatusCode
	if statusCode/100 == 2 {
		return false
	}
	if statusCode/100 == 5 {
		return true
	}
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusRequestTimeout, http.StatusTooManyRequests:
		return true
	}
	return monitor.IsChannelError(&bizErr.Error, statusCode)
}

func processChannelRelayError(ctx context.Context, userId int, channelId int, channelName string, err model.ErrorWithStatusCode) {
	logger.Errorf(ctx, "relay error (channel id %d, user id: %d): %s", channelId, userId, err.Message)
	// https://platform.openai.com/docs/guides/error-codes/api-errors
	if monitor.ShouldDisableChannel(&err.Error, err.StatusCode) {
		monitor.DisableChannel(channelId, channelName, err.Message)
	} else {
		monitor.Emit(channelId, false)
	}
}

func RelayNotImplemented(c *gin.Context) {
	err := model.Error{
		Message: "API not implemented",
		Type:    "one_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	err := model.Error{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}
