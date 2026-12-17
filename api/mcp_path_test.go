package api

import (
	"bytes"
	"context"
	"crynux_as/api/llm"
	asmcp "crynux_as/api/mcp"
	"crynux_as/api/raw_task"
	"crynux_as/api/result"
	"crynux_as/config"
	"crynux_as/models"
	"crynux_as/utils"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRemoteMCPProjectCredentials(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&models.User{}, &models.Project{}); err != nil {
		t.Fatal(err)
	}
	config.SetDBForTest(db)
	t.Cleanup(func() { config.SetDBForTest(nil) })

	project := models.Project{
		Name: "MCP", EndpointToken: "endpoint", APIKeyHash: utils.HashToken("secret"),
		Status: models.ProjectStatusActive,
	}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	other := models.Project{
		Name: "Other", EndpointToken: "other", APIKeyHash: utils.HashToken("other-secret"),
		Status: models.ProjectStatusActive,
	}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}

	engine := gin.New()
	llm.InitRoutes(engine)
	rawGroup := engine.Group("/api/:endpoint_token/v1")
	rawGroup.Use(llm.ProjectAuthMiddleware())
	raw_task.InitRoutes(rawGroup)
	asmcp.InitRoutes(engine)
	result.InitRoutes(engine)
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	client := &http.Client{Timeout: 5 * time.Second}

	request := func(method, path, bearer, session, body string) *httptest.ResponseRecorder {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		return response
	}
	const initMessage = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	const path = "/api/endpoint/secret/mcp"
	for _, endpoint := range []struct{ path, bearer string }{
		{path, ""},
		{"/api/endpoint/mcp", "secret"},
	} {
		response := request(http.MethodPost, endpoint.path, endpoint.bearer, "", initMessage)
		session := response.Header().Get("Mcp-Session-Id")
		if response.Code != http.StatusOK || session == "" {
			t.Fatalf("initialize returned %d, session=%q, body=%s", response.Code, session, response.Body)
		}
		response = request(http.MethodPost, endpoint.path, endpoint.bearer, session, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "get_cost_level") {
			t.Fatalf("tools/list returned %d: %s", response.Code, response.Body)
		}
		response = request(http.MethodPost, endpoint.path, endpoint.bearer, session, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_cost_level","arguments":{}}}`)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "priority_gwei") || strings.Contains(response.Body.String(), `"isError":true`) {
			t.Fatalf("get_cost_level returned %d: %s", response.Code, response.Body)
		}

		streamRequest, err := http.NewRequest(http.MethodGet, server.URL+endpoint.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		streamRequest.Header.Set("Accept", "text/event-stream")
		streamRequest.Header.Set("Mcp-Session-Id", session)
		if endpoint.bearer != "" {
			streamRequest.Header.Set("Authorization", "Bearer "+endpoint.bearer)
		}
		stream, err := client.Do(streamRequest)
		if err != nil {
			t.Fatal(err)
		}
		stream.Body.Close()
		if stream.StatusCode != http.StatusAccepted || stream.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("GET returned %d with headers %v", stream.StatusCode, stream.Header)
		}

		response = request(http.MethodDelete, endpoint.path, endpoint.bearer, session, "")
		if response.Code < 200 || response.Code >= 300 {
			t.Fatalf("DELETE returned %d: %s", response.Code, response.Body)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		for _, deniedPath := range []string{"/api/endpoint/wrong/mcp", "/api/endpoint/other-secret/mcp"} {
			if response := request(method, deniedPath, "", "", ""); response.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s returned %d", method, deniedPath, response.Code)
			}
		}
	}
	if response := request(http.MethodGet, "/api/endpoint/v1/cost_level", "", "", ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("Raw Task route without bearer returned %d", response.Code)
	}
	if response := request(http.MethodGet, "/api/result/unknown/video", "", "", ""); response.Code != http.StatusNotFound {
		t.Fatalf("public result route returned %d", response.Code)
	}

	if err := db.Model(&project).Update("api_key_hash", utils.HashToken("rotated")).Error; err != nil {
		t.Fatal(err)
	}
	if response := request(http.MethodPost, path, "", "", initMessage); response.Code != http.StatusUnauthorized {
		t.Fatalf("rotated key returned %d", response.Code)
	}
	if response := request(http.MethodPost, "/api/endpoint/rotated/mcp", "", "", initMessage); response.Code != http.StatusOK {
		t.Fatalf("replacement key returned %d: %s", response.Code, response.Body)
	}
	if err := db.Model(&project).Update("status", models.ProjectStatusDisabled).Error; err != nil {
		t.Fatal(err)
	}
	if response := request(http.MethodPost, "/api/endpoint/rotated/mcp", "", "", initMessage); response.Code != http.StatusUnauthorized {
		t.Fatalf("disabled project returned %d", response.Code)
	}
}

func TestCredentialedMCPRequestLogs(t *testing.T) {
	var output bytes.Buffer
	logger := logrus.StandardLogger()
	originalOutput, originalLevel := logger.Out, logger.Level
	logger.SetOutput(&output)
	logger.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logger.SetOutput(originalOutput)
		logger.SetLevel(originalLevel)
	})

	engine := gin.New()
	engine.Use(AccessLogger(logger), recoverHTTPRequest())
	engine.GET("/api/:endpoint_token/:api_key/mcp", func(c *gin.Context) {
		panic(c.Request.URL.String())
	})
	const credential = "path-secret"
	const path = "/api/endpoint/" + credential + "/mcp"
	for _, scenario := range []struct {
		path, referer string
		status        int
	}{
		{path, "", http.StatusInternalServerError},
		{path + "/missing", "", http.StatusNotFound},
		{"/missing", "https://example.test/api/endpoint/%70ath-secret/mcp", http.StatusNotFound},
	} {
		req := httptest.NewRequest(http.MethodGet, scenario.path, nil)
		req.Header.Set("Referer", scenario.referer)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		if response.Code != scenario.status {
			t.Fatalf("%s returned %d, want %d", scenario.path, response.Code, scenario.status)
		}
	}
	if logs := output.String(); strings.Contains(logs, credential) || strings.Contains(logs, "%70ath-secret") || !strings.Contains(logs, "[redacted]") {
		t.Fatalf("unexpected access or recovery logs: %s", logs)
	}
}
