package router

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// accessTokenExemptRoutes are /api routes that never reach dashboard
// authentication, so a personal access token has no rule to satisfy there.
var accessTokenExemptRoutes = []string{
	// Anonymous pages and setup.
	"GET /api/setup",
	"POST /api/setup",
	"GET /api/status",
	"GET /api/uptime/status",
	"GET /api/notice",
	"GET /api/user-agreement",
	"GET /api/privacy-policy",
	"GET /api/about",
	"GET /api/home_page_content",
	"GET /api/ratio_config",
	"GET /api/user/groups",

	// Anonymous account entry points.
	"GET /api/verification",
	"GET /api/reset_password",
	"POST /api/user/reset",
	"POST /api/user/register",
	"GET /api/user/login/encryption-key",
	"POST /api/user/login",
	"POST /api/user/login/2fa",
	"POST /api/user/login/verify",
	"POST /api/user/login/passkey/begin",
	"POST /api/user/login/passkey/finish",
	"POST /api/user/passkey/login/begin",
	"POST /api/user/passkey/login/finish",
	"GET /api/oauth/wechat",
	"GET /api/oauth/telegram/login",
	"GET /api/oauth/telegram/bind/:flow_token",

	// Browser session cookie endpoints.
	"POST /api/user/auth/refresh",
	"POST /api/user/auth/logout",

	// Payment callbacks.
	"POST /api/stripe/webhook",
	"POST /api/creem/webhook",
	"POST /api/waffo/webhook",
	"POST /api/waffo-pancake/webhook/:env",
	"GET /api/user/epay/notify",
	"POST /api/user/epay/notify",
	"GET /api/subscription/epay/notify",
	"POST /api/subscription/epay/notify",
	"GET /api/subscription/epay/return",
	"POST /api/subscription/epay/return",

	// API key authentication (TokenAuthReadOnly).
	"GET /api/usage/token/",
	"GET /api/log/token",

	// OAuth provider access tokens use their own scope checks. The OPTIONS
	// route is the CORS preflight, which carries no credential.
	"OPTIONS /api/v1/oauth/tokens",
	"GET /api/v1/oauth/tokens",
	"GET /api/v1/oauth/balance",
}

// accessTokenHelperRoutes are declared through handlePermissionRoute outside
// channelPermissionRoutes.
var accessTokenHelperRoutes = map[string]authz.Permission{
	"GET /api/task_plugin_options": authz.TaskPluginBind,
	"GET /api/audit":               authz.AuditRead,
}

func newAccessTokenScopeTestEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	// A permission route that is also in the static table panics here.
	require.NotPanics(t, func() {
		SetApiRouter(engine)
		SetOAuthRouter(engine)
		SetDashboardRouter(engine)
		SetRelayRouter(engine)
		SetTaskPluginProtocolRouter(engine)
		SetVideoRouter(engine)
		SetTaskRouter(engine)
	})
	return engine
}

func TestAccessTokenRouteRulesCoverEveryDashboardRoute(t *testing.T) {
	engine := newAccessTokenScopeTestEngine(t)
	exempt := map[string]bool{}
	for _, key := range accessTokenExemptRoutes {
		exempt[key] = true
	}
	registered := map[string]bool{}
	panel := map[string]bool{}
	for _, route := range engine.Routes() {
		if !strings.HasPrefix(route.Path, "/api/") && !strings.HasPrefix(route.Path, "/pg/") {
			continue
		}
		key := route.Method + " " + route.Path
		registered[key] = true
		if !exempt[key] {
			panel[key] = true
		}
	}
	for _, key := range accessTokenExemptRoutes {
		assert.True(t, registered[key], "exempt route %s is no longer registered", key)
	}

	declared := map[string]int{}
	for _, key := range middleware.AccessTokenRouteRuleKeys() {
		declared[key]++
	}
	for key := range panel {
		assert.Equal(t, 1, declared[key], "panel route %s must be declared exactly once", key)
	}
	for key := range declared {
		assert.True(t, panel[key], "declared route %s is not a registered panel route", key)
	}

	permissionRoutes := map[string]authz.Permission{}
	for _, route := range channelPermissionRoutes {
		permissionRoutes[route.method+" "+joinPaths("/api/channel", route.path)] = route.permission
	}
	for key, permission := range accessTokenHelperRoutes {
		permissionRoutes[key] = permission
	}
	for key, permission := range permissionRoutes {
		rule, ok := middleware.AccessTokenRouteRule(key)
		require.True(t, ok, key)
		assert.Equal(t, "scope", rule.Kind(), key)
		assert.Equal(t, service.AccessTokenScopeOf(permission), rule.Scope(), key)
	}
}

func TestDashboardPerfMetricsRequiresAdminReadAccess(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.UserAccessToken{}, &model.AuditLog{}, &model.PerfMetric{}))
	engine := gin.New()
	SetApiRouter(engine)
	for _, tc := range []struct {
		name, scope string
		role, want  int
	}{
		{"guest", "", 0, http.StatusUnauthorized},
		{"member", "log:read", common.RoleCommonUser, http.StatusForbidden},
		{"admin-profile", "profile:read", common.RoleAdminUser, http.StatusForbidden},
		{"admin-log", "log:read", common.RoleAdminUser, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/data/perf-metrics/summary", nil)
			if tc.role != 0 {
				user := model.User{Username: tc.name, AffCode: tc.name, Role: tc.role, Group: "default", Status: common.UserStatusEnabled}
				require.NoError(t, model.DB.Create(&user).Error)
				suffix, err := common.GenerateRandomCharsKey(43)
				require.NoError(t, err)
				raw := model.AccessTokenPrefix + suffix
				token := model.UserAccessToken{Name: tc.name, TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
				require.NoError(t, token.SetScopes([]string{tc.scope}))
				require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))
				req.Header.Set("Authorization", "Bearer "+raw)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			assert.Equal(t, tc.want, recorder.Code)
			assert.Contains(t, recorder.Header().Get("Cache-Control"), "no-store")
		})
	}
}

func TestOAuthTokensRouteCORSFollowsRegisteredRedirectOrigins(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.OAuthAccessToken{}))
	settings := system_setting.GetOAuthServerSettings()
	previousSettings := *settings
	t.Cleanup(func() { *settings = previousSettings })
	settings.Enabled = true
	settings.RedirectURIs = "cherrystudio://oauth/callback\nhttp://127.0.0.1:5173/oauth/callback\nhttps://Chat.Example.com:443/oauth/callback"
	user := model.User{Username: "oauth-cors", AffCode: "oauth-cors", Role: common.RoleCommonUser, Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&user).Error)
	require.NoError(t, model.DB.Create(&model.Token{UserId: user.Id, Key: "oauth-cors-key", Name: "oauth-cors", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}).Error)
	const accessToken = "oauth-cors-access-token"
	require.NoError(t, model.CreateOAuthAccessToken(nil, &model.OAuthAccessToken{TokenHash: common.GenerateHMAC(accessToken), UserId: user.Id, ClientID: "oauth-cors-client", Scopes: "tokens:read", ExpiresAt: common.GetTimestamp() + 60}))

	// Same order as SetRouter: SetRelayRouter gives the engine a CORS middleware
	// that allows every origin, and it must not answer for this route.
	engine := gin.New()
	SetApiRouter(engine)
	SetRelayRouter(engine)

	const tokens = `{"data":[{"token":"sk-oauth-cors-key"}]}`
	const invalidToken = `{"error":"invalid_token","error_description":"access token is invalid"}`
	for _, tc := range []struct {
		name, method, origin, bearer string
		want                         int
		allowOrigin, wantBody        string
	}{
		{name: "preflight from a registered origin", method: http.MethodOptions, origin: "http://127.0.0.1:5173", want: http.StatusNoContent, allowOrigin: "http://127.0.0.1:5173"},
		{name: "preflight from another origin", method: http.MethodOptions, origin: "http://localhost:5173", want: http.StatusForbidden},
		{name: "rejected token", method: http.MethodGet, origin: "http://127.0.0.1:5173", bearer: "unknown", want: http.StatusUnauthorized, allowOrigin: "http://127.0.0.1:5173", wantBody: invalidToken},
		{name: "valid token", method: http.MethodGet, origin: "http://127.0.0.1:5173", bearer: accessToken, want: http.StatusOK, allowOrigin: "http://127.0.0.1:5173", wantBody: tokens},
		{name: "redirect URI written with default port and upper case", method: http.MethodGet, origin: "https://chat.example.com", bearer: accessToken, want: http.StatusOK, allowOrigin: "https://chat.example.com", wantBody: tokens},
		{name: "valid token from another origin", method: http.MethodGet, origin: "http://localhost:5173", bearer: accessToken, want: http.StatusOK, wantBody: tokens},
		{name: "origin that extends a registered host", method: http.MethodGet, origin: "https://chat.example.com.evil.test", bearer: accessToken, want: http.StatusOK, wantBody: tokens},
		{name: "custom scheme redirect URI is not a web origin", method: http.MethodGet, origin: "cherrystudio://oauth", bearer: accessToken, want: http.StatusOK, wantBody: tokens},
		{name: "client outside a browser", method: http.MethodGet, bearer: accessToken, want: http.StatusOK, wantBody: tokens},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/api/v1/oauth/tokens", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			wantMethods, wantHeaders := "", ""
			if tc.method == http.MethodOptions {
				req.Header.Set("Access-Control-Request-Method", http.MethodGet)
				req.Header.Set("Access-Control-Request-Headers", "authorization")
				if tc.allowOrigin != "" {
					wantMethods, wantHeaders = http.MethodGet, "Authorization"
				}
			} else {
				req.Header.Set("Authorization", "Bearer "+tc.bearer)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			require.Equal(t, tc.want, recorder.Code)
			assert.Equal(t, tc.allowOrigin, strings.Join(recorder.Header().Values("Access-Control-Allow-Origin"), ","))
			assert.Equal(t, wantMethods, recorder.Header().Get("Access-Control-Allow-Methods"))
			assert.Equal(t, wantHeaders, recorder.Header().Get("Access-Control-Allow-Headers"))
			assert.Empty(t, recorder.Header().Get("Access-Control-Allow-Credentials"))
			assert.Contains(t, recorder.Header().Values("Vary"), "Origin")
			if tc.wantBody != "" {
				assert.JSONEq(t, tc.wantBody, recorder.Body.String())
			}
		})
	}
}

func TestAccessTokenCatalogCoversEveryPermission(t *testing.T) {
	catalog := service.AccessTokenCatalog(1, common.RoleRootUser)
	scopes := map[string]bool{}
	resources := map[string]int{}
	for _, group := range catalog {
		for _, resource := range group.Resources {
			resources[resource.Resource]++
			for _, action := range resource.Actions {
				scopes[resource.Resource+":"+action.Action] = true
			}
		}
	}
	for _, permission := range authz.AllPermissions() {
		assert.True(t, scopes[service.AccessTokenScopeOf(permission)], "root catalog lacks %s", service.AccessTokenScopeOf(permission))
	}
	for resource, count := range resources {
		assert.Equal(t, 1, count, "resource %s appears in more than one catalog entry", resource)
	}
}

func TestAccessTokenVerificationScopesAreAllListed(t *testing.T) {
	files, err := filepath.Glob("../service/*.go")
	require.NoError(t, err)
	fileSet := token.NewFileSet()
	var scopes []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, file, nil, 0)
		require.NoError(t, err)
		for _, declaration := range parsed.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				value := spec.(*ast.ValueSpec)
				for i, name := range value.Names {
					if !strings.HasPrefix(name.Name, "VerificationScope") || i >= len(value.Values) {
						continue
					}
					literal, ok := value.Values[i].(*ast.BasicLit)
					require.True(t, ok, name.Name)
					scope, err := strconv.Unquote(literal.Value)
					require.NoError(t, err)
					scopes = append(scopes, scope)
				}
			}
		}
	}
	require.NotEmpty(t, scopes)
	for _, scope := range scopes {
		_, listed := service.AccessTokenVerificationScope(scope)
		assert.True(t, listed, "verification scope %s has no access token rule", scope)
	}
}

func TestDashboardPOSTAliases(t *testing.T) {
	engine := newAccessTokenScopeTestEngine(t)
	handlers := make(map[string]string)
	for _, route := range engine.Routes() {
		handlers[route.Method+" "+route.Path] = route.Handler
	}
	samplePath := strings.NewReplacer(
		":id", "42", ":provider_id", "7", ":sid", "session", ":binding_type", "email",
		":node_name", "node-a", ":key", "example", ":version", "1.0.0",
	)
	for _, tc := range []struct{ original, postPath string }{
		{"DELETE /api/user/sessions/:sid", "/api/user/sessions/:sid/revoke"},
		{"DELETE /api/user/self", "/api/user/self/close"},
		{"PATCH /api/user/access_tokens/:id", "/api/user/access_tokens/:id/update"},
		{"DELETE /api/user/access_tokens/:id", "/api/user/access_tokens/:id/delete"},
		{"DELETE /api/user/access_tokens/legacy", "/api/user/access_tokens/legacy/revoke"},
		{"DELETE /api/user/passkey", "/api/user/passkey/remove"},
		{"DELETE /api/user/oauth/bindings/:provider_id", "/api/user/oauth/bindings/:provider_id/unbind"},
		{"DELETE /api/user/:id/oauth/bindings/:provider_id", "/api/user/:id/oauth/bindings/:provider_id/unbind"},
		{"DELETE /api/user/:id/bindings/:binding_type", "/api/user/:id/bindings/:binding_type/clear"},
		{"DELETE /api/user/:id", "/api/user/:id/delete"},
		{"DELETE /api/user/:id/reset_passkey", "/api/user/:id/reset_passkey"},
		{"DELETE /api/user/:id/2fa", "/api/user/:id/2fa/disable"},
		{"PATCH /api/subscription/admin/plans/:id", "/api/subscription/admin/plans/:id/status"},
		{"DELETE /api/subscription/admin/user_subscriptions/:id", "/api/subscription/admin/user_subscriptions/:id/delete"},
		{"PATCH /api/option/request_policy", "/api/option/request_policy"},
		{"PATCH /api/option/model_pricing", "/api/option/model_pricing"},
		{"DELETE /api/option/channel_affinity_cache", "/api/option/channel_affinity_cache/clear"},
		{"DELETE /api/custom-oauth-provider/:id", "/api/custom-oauth-provider/:id/delete"},
		{"DELETE /api/performance/disk_cache", "/api/performance/disk_cache/clear"},
		{"DELETE /api/performance/logs", "/api/performance/logs/clear"},
		{"DELETE /api/plugin/task/:key/versions/:version", "/api/plugin/task/:key/versions/:version/delete"},
		{"DELETE /api/token/:id", "/api/token/:id/delete"},
		{"DELETE /api/redemption/invalid", "/api/redemption/invalid/clear"},
		{"DELETE /api/redemption/:id", "/api/redemption/:id/delete"},
		{"DELETE /api/system-task/history", "/api/system-task/history/clear"},
		{"DELETE /api/system-info/stale-instances", "/api/system-info/stale-instances/clear"},
		{"DELETE /api/system-info/instances/:node_name", "/api/system-info/instances/:node_name/delete"},
		{"DELETE /api/prefill_group/:id", "/api/prefill_group/:id/delete"},
		{"DELETE /api/vendors/:id", "/api/vendors/:id/delete"},
		{"DELETE /api/models/:id", "/api/models/:id/delete"},
		{"DELETE /api/deployments/:id", "/api/deployments/:id/delete"},
		{"DELETE /api/channel/disabled", "/api/channel/disabled/clear"},
		{"DELETE /api/channel/:id", "/api/channel/:id/actions/delete"},
		{"DELETE /api/channel/ollama/delete", "/api/channel/ollama/delete"},
	} {
		t.Run(tc.original, func(t *testing.T) {
			post := "POST " + tc.postPath
			require.NotEmpty(t, handlers[tc.original])
			require.Equal(t, handlers[tc.original], handlers[post])
			originalRule, ok := middleware.AccessTokenRouteRule(tc.original)
			require.True(t, ok)
			postRule, ok := middleware.AccessTokenRouteRule(post)
			require.True(t, ok)
			assert.Equal(t, originalRule, postRule)

			for _, request := range []string{tc.original, post} {
				method, path, _ := strings.Cut(request, " ")
				req := httptest.NewRequest(method, samplePath.Replace(path), nil)
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Origin", "https://other.example")
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)
				assert.Equal(t, http.StatusUnauthorized, rec.Code, request)
			}
		})
	}
}

func TestDashboardPOSTAuthorizationAndAudit(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.UserAccessToken{}, &model.AuditLog{}, &model.Option{}))
	engine := gin.New()
	SetApiRouter(engine)
	user := model.User{Username: "post-user", AffCode: "post", Role: common.RoleRootUser, Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&user).Error)
	raw := model.AccessTokenPrefix + strings.Repeat("a", 43)
	token := model.UserAccessToken{Name: "dashboard", TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
	require.NoError(t, token.SetScopes([]string{"api_key:write", "account_security:write", "ops:write", "option:write"}))
	require.NoError(t, model.CreateUserAccessToken(user.Id, &token, service.AccessTokenMaxPerUser))

	for _, tc := range []struct{ path, code string }{
		{"/api/models/42/delete", "ACCESS_TOKEN_SCOPE_DENIED"},
		{"/api/channel/42/actions/delete", "ACCESS_TOKEN_SCOPE_DENIED"},
		{"/api/user/access_tokens/1/update", "AUTH_SESSION_REQUIRED"},
		{"/api/user/access_tokens/1/delete", "AUTH_SESSION_REQUIRED"},
		{"/api/user/self/close", "SECURITY_PROOF_REQUIRED"},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+raw)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code, tc.path)
		assert.Contains(t, rec.Body.String(), tc.code)
	}

	// A stale pricing change has the same conflict contract over both methods.
	const stale = `{"changes":[{"model_name":"example","expected_version":"outdated","pricing":{}}]}`
	for _, method := range []string{http.MethodPatch, http.MethodPost} {
		req := httptest.NewRequest(method, "/api/option/model_pricing", strings.NewReader(stale))
		req.Header.Set("Authorization", "Bearer "+raw)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusConflict, rec.Code, method)
		assert.JSONEq(t, `{"success":false,"message":"model pricing changed; reload before saving: example"}`, rec.Body.String())
	}

	key := model.Token{UserId: user.Id, Name: "test", Key: "dashboard-test-key"}
	require.NoError(t, model.DB.Create(&key).Error)
	for _, tc := range []struct {
		path, action string
		success      bool
	}{
		{"/api/token/" + strconv.Itoa(key.Id) + "/delete", "token.delete", true},
		{"/api/performance/logs/clear?mode=invalid", "performance.clear_logs", false},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+raw)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, tc.path)
		var entries []model.AuditLog
		require.NoError(t, model.LOG_DB.Where("action = ?", tc.action).Find(&entries).Error)
		require.Len(t, entries, 1)
		assert.Equal(t, http.MethodPost, entries[0].Method)
		assert.Equal(t, tc.success, entries[0].Success)
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", key.Id).Count(&count).Error)
	assert.Zero(t, count)
}
