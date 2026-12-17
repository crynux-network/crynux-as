package api

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

const accessLogTimeFormat = "02/Jan/2006:15:04:05 -0700"

// Also redact generated keys on paths that do not match an MCP route.
var mcpCredentialPaths = []*regexp.Regexp{
	regexp.MustCompile(`(/api/[^/?#\s]+/)[^/?#\s]+(/mcp(?:[/\s?#]|$))`),
	regexp.MustCompile(`(/api/[0-9a-f]{64}/)[0-9a-f]{64}([/\s?#]|$)`),
}

func redactMCPCredential(value string) string {
	decoded, err := url.PathUnescape(value)
	if err != nil {
		decoded = value
	}
	redacted := decoded
	for _, pattern := range mcpCredentialPaths {
		redacted = pattern.ReplaceAllString(redacted, "${1}[redacted]${2}")
	}
	if redacted == decoded {
		return value
	}
	return redacted
}

func recoverHTTPRequest() gin.HandlerFunc {
	standardRecovery := gin.Recovery()
	privateRecovery := gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, _ any) {
		logrus.Errorf("Panic on credentialed MCP request:\n%s", debug.Stack())
		c.AbortWithStatus(http.StatusInternalServerError)
	})
	return func(c *gin.Context) {
		if redactMCPCredential(c.Request.URL.Path) != c.Request.URL.Path ||
			redactMCPCredential(c.Request.Referer()) != c.Request.Referer() {
			privateRecovery(c)
			return
		}
		standardRecovery(c)
	}
}

func AccessLogger(logger logrus.FieldLogger, notLogged ...string) gin.HandlerFunc {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}

	var skip map[string]struct{}
	if len(notLogged) > 0 {
		skip = make(map[string]struct{}, len(notLogged))
		for _, path := range notLogged {
			skip[path] = struct{}{}
		}
	}

	return func(c *gin.Context) {
		path := redactMCPCredential(c.Request.URL.Path)
		start := time.Now()

		c.Next()

		if _, ok := skip[path]; ok {
			return
		}

		stop := time.Since(start)
		latency := int(math.Ceil(float64(stop.Nanoseconds()) / 1000000.0))
		statusCode := c.Writer.Status()
		clientIP := c.ClientIP()
		clientUserAgent := redactMCPCredential(c.Request.UserAgent())
		referer := redactMCPCredential(c.Request.Referer())
		dataLength := c.Writer.Size()
		if dataLength < 0 {
			dataLength = 0
		}

		entry := logger.WithFields(logrus.Fields{
			"hostname":   hostname,
			"statusCode": statusCode,
			"latency":    latency,
			"clientIP":   clientIP,
			"method":     c.Request.Method,
			"path":       path,
			"referer":    referer,
			"dataLength": dataLength,
			"userAgent":  clientUserAgent,
		})

		if len(c.Errors) > 0 {
			if path == c.Request.URL.Path && referer == c.Request.Referer() {
				entry.Debug(redactMCPCredential(c.Errors.ByType(gin.ErrorTypePrivate).String()))
			} else {
				entry.Debug("Request failed")
			}
			return
		}

		msg := fmt.Sprintf("%s - %s [%s] \"%s %s\" %d %d \"%s\" \"%s\" (%dms)", clientIP, hostname, time.Now().Format(accessLogTimeFormat), c.Request.Method, path, statusCode, dataLength, referer, clientUserAgent, latency)
		entry.Debug(msg)
	}
}
