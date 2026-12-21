package controller

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func newAdvancedCustomModelListChannel(baseURL string, key string, upstreamPath string, auth *dto.AdvancedCustomRouteAuth) *model.Channel {
	config := &dto.AdvancedCustomConfig{
		Routes: []dto.AdvancedCustomRoute{
			{
				IncomingPath: dto.AdvancedCustomModelListPath,
				UpstreamPath: upstreamPath,
				Converter:    "none",
				Auth:         auth,
			},
		},
	}
	channel := &model.Channel{
		Type:    constant.ChannelTypeAdvancedCustom,
		Key:     key,
		BaseURL: &baseURL,
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: config})
	return channel
}

func TestParseOpenAIModelIDsStrictResponseContract(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		want      []string
		wantError string
	}{
		{name: "malformed JSON", body: `{"data":`, wantError: "invalid OpenAI Models response"},
		{name: "missing data", body: `{"object":"list"}`, wantError: "data is required"},
		{name: "null data", body: `{"data":null}`, wantError: "data is required"},
		{name: "empty data", body: `{"data":[]}`, wantError: "no valid model IDs"},
		{name: "all IDs empty", body: `{"data":[{"id":""},{"id":"   "}]}`, wantError: "no valid model IDs"},
		{
			name: "filters empty IDs and normalizes valid IDs",
			body: `{"data":[{"id":" gpt-4.1 "},{"id":""},{"id":"gpt-4.1"},{"id":"o3"}]}`,
			want: []string{"gpt-4.1", "o3"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			models, err := parseOpenAIModelIDs([]byte(test.body))
			if test.wantError != "" {
				require.ErrorContains(t, err, test.wantError)
				require.Nil(t, models)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.want, models)
		})
	}
}

func TestFetchAdvancedCustomModelsAppliesHeaderOverrideAfterRouteAuth(t *testing.T) {
	type receivedRequest struct {
		Headers http.Header
		Host    string
	}
	received := make(chan receivedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- receivedRequest{Headers: r.Header.Clone(), Host: r.Host}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "secret-key", "/provider/models", &dto.AdvancedCustomRouteAuth{
		Type:  dto.AdvancedCustomAuthTypeHeader,
		Name:  "X-Route-Key",
		Value: "route-{api_key}",
	})
	headerOverride := `{
		"X-Route-Key":"global-{api_key}",
		"X-Static":"static-value",
		"X-Client":"{client_header:X-Client}",
		"Host":"models.example.test",
		"*":""
	}`
	channel.HeaderOverride = &headerOverride

	models, err := fetchChannelUpstreamModelIDs(channel)
	require.NoError(t, err)
	require.Equal(t, []string{"gpt-4.1"}, models)

	request := <-received
	require.Equal(t, "global-secret-key", request.Headers.Get("X-Route-Key"))
	require.Equal(t, "static-value", request.Headers.Get("X-Static"))
	require.Empty(t, request.Headers.Get("X-Client"))
	require.Equal(t, "models.example.test", request.Host)
}

func TestFetchAdvancedCustomModelsUsesEnabledSavedMultiKey(t *testing.T) {
	authorization := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization <- r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1-mini"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "disabled-key\nenabled-key", "/v1/models", nil)
	channel.ChannelInfo = model.ChannelInfo{
		IsMultiKey: true,
		MultiKeyStatusList: map[int]int{
			0: common.ChannelStatusManuallyDisabled,
			1: common.ChannelStatusEnabled,
		},
	}

	models, err := fetchChannelUpstreamModelIDs(channel)
	require.NoError(t, err)
	require.Equal(t, []string{"gpt-4.1-mini"}, models)
	require.Equal(t, "Bearer enabled-key", <-authorization)
}

func TestFetchAdvancedCustomModelsRejectsNonOKResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"data":[{"id":"must-not-be-used"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "secret-key", "/v1/models", nil)
	models, err := fetchChannelUpstreamModelIDs(channel)
	require.ErrorContains(t, err, "status code: 502")
	require.Nil(t, models)
}

func TestFetchAdvancedCustomModelsRedactsQueryKeyFromTransportErrors(t *testing.T) {
	const secret = "secret key/+"
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	baseURL := server.URL
	server.Close()

	channel := newAdvancedCustomModelListChannel(baseURL, secret, "/v1/models", &dto.AdvancedCustomRouteAuth{
		Type:  dto.AdvancedCustomAuthTypeQuery,
		Name:  "custom-token",
		Value: "prefix-{api_key}",
	})

	_, err := fetchChannelUpstreamModelIDs(channel)
	require.Error(t, err)
	require.NotContains(t, err.Error(), secret)
	require.NotContains(t, err.Error(), "custom-token")
	require.NotContains(t, err.Error(), "prefix-")

	direct := sanitizeFetchModelsError(&url.Error{
		Op:  http.MethodGet,
		URL: baseURL + "/v1/models?custom-token=prefix-" + url.QueryEscape(secret),
		Err: errors.New("connection refused"),
	}, secret)
	require.EqualError(t, direct, "connection refused")

	queryValue := "prefix-" + secret
	queryError := sanitizeAdvancedCustomRequestError(
		errors.New("dial "+queryValue+": connection refused"),
		queryValue,
		baseURL+"/v1/models?custom-token="+url.QueryEscape(queryValue),
	)
	require.NotContains(t, queryError.Error(), queryValue)
	require.EqualError(t, queryError, "dial [REDACTED]: connection refused")
}

func TestFetchOrdinaryOpenAIModelsKeepsExistingEmptyDataBehavior(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list"}`))
	}))
	defer server.Close()

	baseURL := server.URL
	channel := &model.Channel{
		Type:    constant.ChannelTypeOpenAI,
		Key:     "ordinary-key",
		BaseURL: &baseURL,
	}
	models, err := fetchChannelUpstreamModelIDs(channel)
	require.NoError(t, err)
	require.Empty(t, models)
}

func TestFetchModelsAdvancedCustomCreatePreview(t *testing.T) {
	receivedAuthorization := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuthorization <- r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[{"id":"preview-model"}]}`))
	}))
	defer server.Close()

	config := dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
		IncomingPath: dto.AdvancedCustomModelListPath,
		UpstreamPath: "/preview/models",
		Converter:    "none",
	}}}
	configBytes, err := common.Marshal(config)
	require.NoError(t, err)
	rawConfig := string(configBytes)
	baseURL := server.URL
	emptyProxy := ""
	req := fetchModelsRequest{
		BaseURL:        &baseURL,
		Type:           constant.ChannelTypeAdvancedCustom,
		Key:            "create-preview-key",
		AdvancedCustom: &rawConfig,
		Proxy:          &emptyProxy,
	}
	body, err := common.Marshal(req)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	FetchModels(ctx)

	var response struct {
		Success bool     `json:"success"`
		Message string   `json:"message"`
		Data    []string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)
	require.Equal(t, []string{"preview-model"}, response.Data)
	require.Equal(t, "Bearer create-preview-key", <-receivedAuthorization)
}

func TestFetchModelsAdvancedCustomEditPreviewUsesSavedKeyAndExplicitClears(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	receivedHeaders := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders <- r.Header.Clone()
		_, _ = w.Write([]byte(`{"data":[{"id":"edited-preview-model"}]}`))
	}))
	defer server.Close()

	savedChannel := newAdvancedCustomModelListChannel("http://127.0.0.1:1", "disabled-saved-key\nenabled-saved-key", "/saved/models", nil)
	savedChannel.Name = "saved advanced channel"
	savedChannel.Models = "old-model"
	savedChannel.ChannelInfo = model.ChannelInfo{
		IsMultiKey: true,
		MultiKeyStatusList: map[int]int{
			0: common.ChannelStatusManuallyDisabled,
			1: common.ChannelStatusEnabled,
		},
	}
	savedHeaderOverride := `{"X-Saved":"must-not-be-sent"}`
	savedChannel.HeaderOverride = &savedHeaderOverride
	savedChannel.SetSetting(dto.ChannelSettings{Proxy: "http://127.0.0.1:1"})
	require.NoError(t, db.Create(savedChannel).Error)

	preserved, err := buildAdvancedCustomModelPreviewChannel(fetchModelsRequest{ChannelID: savedChannel.Id})
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:1", preserved.GetBaseURL())
	require.Equal(t, savedHeaderOverride, *preserved.HeaderOverride)
	require.Equal(t, "http://127.0.0.1:1", preserved.GetSetting().Proxy)

	previewConfig := dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{{
		IncomingPath: dto.AdvancedCustomModelListPath,
		UpstreamPath: "/edited/models",
		Converter:    "none",
	}}}
	configBytes, err := common.Marshal(previewConfig)
	require.NoError(t, err)
	rawConfig := string(configBytes)
	baseURL := server.URL
	explicitEmpty := ""
	req := fetchModelsRequest{
		ChannelID:      savedChannel.Id,
		BaseURL:        &baseURL,
		Type:           constant.ChannelTypeAdvancedCustom,
		Key:            "request-key-must-be-ignored",
		AdvancedCustom: &rawConfig,
		HeaderOverride: &explicitEmpty,
		Proxy:          &explicitEmpty,
	}
	cleared, err := buildAdvancedCustomModelPreviewChannel(fetchModelsRequest{
		ChannelID:      savedChannel.Id,
		BaseURL:        &explicitEmpty,
		AdvancedCustom: &rawConfig,
		HeaderOverride: &explicitEmpty,
		Proxy:          &explicitEmpty,
	})
	require.NoError(t, err)
	require.NotNil(t, cleared.BaseURL)
	require.Empty(t, *cleared.BaseURL)
	require.NotNil(t, cleared.HeaderOverride)
	require.Empty(t, *cleared.HeaderOverride)
	require.Empty(t, cleared.GetSetting().Proxy)

	body, err := common.Marshal(req)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	FetchModels(ctx)

	var response struct {
		Success bool     `json:"success"`
		Message string   `json:"message"`
		Data    []string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)
	require.Equal(t, []string{"edited-preview-model"}, response.Data)
	require.NotContains(t, recorder.Body.String(), "enabled-saved-key")
	require.NotContains(t, recorder.Body.String(), "request-key-must-be-ignored")

	headers := <-receivedHeaders
	require.Equal(t, "Bearer enabled-saved-key", headers.Get("Authorization"))
	require.Empty(t, headers.Get("X-Saved"))
}

func TestUpstreamDiscoveryStagesChangesWithLegacyAutoSync(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"unchanged"},{"id":"new"}]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "fixture", "/v1/models", nil)
	channel.Models = "unchanged,retired"
	channel.Group = "default"
	settings := channel.GetOtherSettings()
	settings.UpstreamModelUpdateCheckEnabled = true
	settings.UpstreamModelUpdateAutoSyncEnabled = true
	channel.SetOtherSettings(settings)
	channel.OtherSettings = channel.OtherSettings[:len(channel.OtherSettings)-1] + `,"vendor_extension":9007199254740993}`
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.UpdateAbilities(nil))

	require.NoError(t, checkAndPersistChannelUpstreamModelUpdates(channel, &settings, false))
	channel, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, "unchanged,retired", channel.Models)
	require.Contains(t, channel.OtherSettings, `"vendor_extension":9007199254740993`)
	require.Equal(t, []string{"new"}, channel.GetOtherSettings().UpstreamModelUpdateLastDetectedModels)
	require.Equal(t, []string{"retired"}, channel.GetOtherSettings().UpstreamModelUpdateLastRemovedModels)
	var routable []string
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id = ?", channel.Id).Pluck("model", &routable).Error)
	require.ElementsMatch(t, []string{"unchanged", "retired"}, routable)
	stale, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	// Without a configured retail price, adding "new" to an enabled channel must be rejected!
	_, _, _, _, _, err = applyChannelUpstreamModelUpdates(channel, []string{"new"}, nil, nil)
	require.ErrorContains(t, err, "no valid retail price configured")
	listing := catalogListingFixture(t, db, channel)
	preview, err := service.ReviewCatalogChange(listing, "", 1)
	require.NoError(t, err)
	_, err = service.ReviewCatalogChange(listing, preview.Digest, 1)
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE TRIGGER fixture_reject_new BEFORE INSERT ON abilities WHEN NEW.model = 'new' BEGIN SELECT RAISE(ABORT, 'fixture insertion failure'); END").Error)
	_, _, _, _, _, err = applyChannelUpstreamModelUpdates(channel, []string{"new"}, nil, nil)
	require.ErrorContains(t, err, "fixture insertion failure")
	retained, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, stale.Models, retained.Models)
	require.Equal(t, stale.OtherSettings, retained.OtherSettings)
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id = ?", channel.Id).Pluck("model", &routable).Error)
	require.ElementsMatch(t, []string{"unchanged", "retired"}, routable)
	require.NoError(t, db.Exec("DROP TRIGGER fixture_reject_new").Error)
	added, _, _, pendingRemoval, changed, err := applyChannelUpstreamModelUpdates(channel, []string{"new"}, nil, nil)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, []string{"new"}, added)
	require.Equal(t, []string{"retired"}, pendingRemoval)
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id = ?", channel.Id).Pluck("model", &routable).Error)
	require.ElementsMatch(t, []string{"unchanged", "retired", "new"}, routable)
	staleSettings := stale.GetOtherSettings()
	require.ErrorContains(t, checkAndPersistChannelUpstreamModelUpdates(stale, &staleSettings, true), "refresh the review")

	require.NoError(t, db.Model(channel).Update("settings", "malformed").Error)
	broken, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	brokenSettings := broken.GetOtherSettings()
	require.Error(t, broken.SaveUpstreamModelReview(brokenSettings, nil, nil))
	broken, err = model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, "malformed", broken.OtherSettings)
}

func TestFailedAdvancedCustomDetectionDoesNotStageFullRemoval(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()

	channel := newAdvancedCustomModelListChannel(server.URL, "secret-key", "/v1/models", nil)
	channel.Name = "empty discovery response"
	channel.Models = "gpt-4.1,o3"
	settings := channel.GetOtherSettings()
	settings.UpstreamModelUpdateCheckEnabled = true
	settings.UpstreamModelUpdateAutoSyncEnabled = true
	channel.SetOtherSettings(settings)
	require.NoError(t, db.Create(channel).Error)

	err := checkAndPersistChannelUpstreamModelUpdates(channel, &settings, true)
	require.ErrorContains(t, err, "no valid model IDs")
	require.Empty(t, settings.UpstreamModelUpdateLastDetectedModels)
	require.Empty(t, settings.UpstreamModelUpdateLastRemovedModels)

	reloaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	persistedSettings := reloaded.GetOtherSettings()
	require.Empty(t, persistedSettings.UpstreamModelUpdateLastDetectedModels)
	require.Empty(t, persistedSettings.UpstreamModelUpdateLastRemovedModels)
	require.Equal(t, "gpt-4.1,o3", reloaded.Models)
}

func TestFetchModelsUsesSharedChannelFetchBehavior(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "first-key" {
			t.Errorf("unexpected x-api-key header: %s", r.Header.Get("x-api-key"))
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected Authorization header: %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":" claude-sonnet "},{"id":"claude-sonnet"}]}`))
	}))
	t.Cleanup(server.Close)

	body, err := common.Marshal(map[string]any{
		"base_url": server.URL,
		"type":     constant.ChannelTypeAnthropic,
		"key":      "first-key\nsecond-key",
	})
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/fetch_models", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")

	FetchModels(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"success":true,"message":"","data":["claude-sonnet"]}`, recorder.Body.String())
}

func TestFetchNewAPIModelsUsesOpenAIContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		assert.Equal(t, "Bearer new-api-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"data":[{"id":"gpt-5"},{"id":" gpt-5-mini "}]}`))
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)

	baseURL := server.URL
	channel := &model.Channel{
		Type:    constant.ChannelTypeNewAPI,
		Key:     "new-api-key",
		BaseURL: &baseURL,
	}

	models, err := fetchChannelUpstreamModelIDs(channel)

	require.NoError(t, err)
	require.Equal(t, []string{"gpt-5", "gpt-5-mini"}, models)
}

func TestNormalizeModelNames(t *testing.T) {
	result := normalizeModelNames([]string{
		" gpt-4o ",
		"",
		"gpt-4o",
		"gpt-4.1",
		"   ",
	})

	require.Equal(t, []string{"gpt-4o", "gpt-4.1"}, result)
}

func TestMergeModelNames(t *testing.T) {
	result := mergeModelNames(
		[]string{"gpt-4o", "gpt-4.1"},
		[]string{"gpt-4.1", " gpt-4.1-mini ", "gpt-4o"},
	)

	require.Equal(t, []string{"gpt-4o", "gpt-4.1", "gpt-4.1-mini"}, result)
}

func TestSubtractModelNames(t *testing.T) {
	result := subtractModelNames(
		[]string{"gpt-4o", "gpt-4.1", "gpt-4.1-mini"},
		[]string{"gpt-4.1", "not-exists"},
	)

	require.Equal(t, []string{"gpt-4o", "gpt-4.1-mini"}, result)
}

func TestIntersectModelNames(t *testing.T) {
	result := intersectModelNames(
		[]string{"gpt-4o", "gpt-4.1", "gpt-4.1", "not-exists"},
		[]string{"gpt-4.1", "gpt-4o-mini", "gpt-4o"},
	)

	require.Equal(t, []string{"gpt-4o", "gpt-4.1"}, result)
}

func TestApplySelectedModelChanges(t *testing.T) {
	t.Run("add and remove together", func(t *testing.T) {
		result := applySelectedModelChanges(
			[]string{"gpt-4o", "gpt-4.1", "claude-3"},
			[]string{"gpt-4.1-mini"},
			[]string{"claude-3"},
		)

		require.Equal(t, []string{"gpt-4o", "gpt-4.1", "gpt-4.1-mini"}, result)
	})

	t.Run("add wins when conflict with remove", func(t *testing.T) {
		result := applySelectedModelChanges(
			[]string{"gpt-4o"},
			[]string{"gpt-4.1"},
			[]string{"gpt-4.1"},
		)

		require.Equal(t, []string{"gpt-4o", "gpt-4.1"}, result)
	})
}

func TestCollectPendingApplyUpstreamModelChanges(t *testing.T) {
	settings := dto.ChannelOtherSettings{
		UpstreamModelUpdateLastDetectedModels: []string{" gpt-4o ", "gpt-4o", "gpt-4.1"},
		UpstreamModelUpdateLastRemovedModels:  []string{" old-model ", "", "old-model"},
	}

	pendingAddModels, pendingRemoveModels := collectPendingApplyUpstreamModelChanges(settings)

	require.Equal(t, []string{"gpt-4o", "gpt-4.1"}, pendingAddModels)
	require.Equal(t, []string{"old-model"}, pendingRemoveModels)
}

func TestNormalizeChannelModelMapping(t *testing.T) {
	modelMapping := `{
		" alias-model ": " upstream-model ",
		"": "invalid",
		"invalid-target": ""
	}`
	channel := &model.Channel{
		ModelMapping: &modelMapping,
	}

	result := normalizeChannelModelMapping(channel)
	require.Equal(t, map[string]string{
		"alias-model": "upstream-model",
	}, result)
}

func TestCollectPendingUpstreamModelChangesFromModels_WithModelMapping(t *testing.T) {
	pendingAddModels, pendingRemoveModels := collectPendingUpstreamModelChangesFromModels(
		[]string{"alias-model", "gpt-4o", "stale-model"},
		[]string{"gpt-4o", "gpt-4.1", "mapped-target"},
		[]string{"gpt-4.1"},
		map[string]string{
			"alias-model": "mapped-target",
		},
	)

	require.Equal(t, []string{}, pendingAddModels)
	require.Equal(t, []string{"stale-model"}, pendingRemoveModels)
}

func TestCollectPendingUpstreamModelChangesFromModels_WithIgnoredRegexPatterns(t *testing.T) {
	pendingAddModels, pendingRemoveModels := collectPendingUpstreamModelChangesFromModels(
		[]string{"gpt-4o"},
		[]string{"gpt-4o", "claude-3-5-sonnet", "sora-video", "gpt-4.1"},
		[]string{"regex:^sora-.*$", "gpt-4.1"},
		nil,
	)

	require.Equal(t, []string{"claude-3-5-sonnet"}, pendingAddModels)
	require.Equal(t, []string{}, pendingRemoveModels)
}

func TestBuildUpstreamModelUpdateTaskNotificationContent_OmitOverflowDetails(t *testing.T) {
	channelSummaries := make([]upstreamModelUpdateChannelSummary, 0, 12)
	for i := 0; i < 12; i++ {
		channelSummaries = append(channelSummaries, upstreamModelUpdateChannelSummary{
			ChannelName: "channel-" + string(rune('A'+i)),
			AddCount:    i + 1,
			RemoveCount: i,
		})
	}

	content := buildUpstreamModelUpdateTaskNotificationContent(
		24,
		12,
		56,
		21,
		[]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12},
		channelSummaries,
		[]string{
			"gpt-4.1", "gpt-4.1-mini", "o3", "o4-mini", "gemini-2.5-pro", "claude-3.7-sonnet",
			"qwen-max", "deepseek-r1", "llama-3.3-70b", "mistral-large", "command-r-plus", "doubao-pro-32k",
			"hunyuan-large",
		},
		[]string{
			"gpt-3.5-turbo", "claude-2.1", "gemini-1.5-pro", "mixtral-8x7b", "qwen-plus", "glm-4",
			"yi-large", "moonshot-v1", "doubao-lite",
		},
	)

	require.Contains(t, content, "其余 4 个渠道已省略")
	require.Contains(t, content, "其余 1 个已省略")
	require.Contains(t, content, "失败渠道 ID（展示 10/12）")
	require.Contains(t, content, "其余 2 个已省略")
}

func TestShouldSendUpstreamModelUpdateNotification(t *testing.T) {
	channelUpstreamModelUpdateNotifyState.Lock()
	channelUpstreamModelUpdateNotifyState.lastNotifiedAt = 0
	channelUpstreamModelUpdateNotifyState.lastChangedChannels = 0
	channelUpstreamModelUpdateNotifyState.lastFailedChannels = 0
	channelUpstreamModelUpdateNotifyState.Unlock()

	baseTime := int64(2000000)

	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime, 6, 0))
	require.False(t, shouldSendUpstreamModelUpdateNotification(baseTime+3600, 6, 0))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+3600, 7, 0))
	require.False(t, shouldSendUpstreamModelUpdateNotification(baseTime+7200, 7, 0))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+8000, 0, 3))
	require.False(t, shouldSendUpstreamModelUpdateNotification(baseTime+9000, 0, 3))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+10000, 0, 4))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+90000, 7, 0))
	require.True(t, shouldSendUpstreamModelUpdateNotification(baseTime+90001, 0, 0))
}

func TestDetectAllChannelUpstreamModelUpdatesRejectsExistingActiveTask(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))

	existing, err := model.CreateSystemTask(model.SystemTaskTypeModelUpdate, nil, nil)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/upstream-models/detect-all", nil)

	DetectAllChannelUpstreamModelUpdates(ctx)

	require.Equal(t, http.StatusConflict, recorder.Code)
	require.Contains(t, recorder.Body.String(), existing.TaskID)
	require.Contains(t, recorder.Body.String(), "已有模型更新任务正在运行或等待中")
}

func catalogListingFixture(t *testing.T, db *gorm.DB, ch *model.Channel) service.CatalogChange {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&model.SupplierScope{}, &model.SupplierCatalog{}, &model.SupplierCharge{}, &model.ModelPricePolicy{}, &model.CatalogChangeApproval{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.Option{}))
	until := common.GetTimestamp() + 3600
	ref := fmt.Sprintf("%x", sha256.Sum256([]byte(ch.Key)))
	cat := model.SupplierCatalog{ChannelID: ch.Id, KeyRef: ref, ObservedAt: until - 3600, ExpiresAt: until, Payload: `{"currency":"USD","group_ratio":{"default":1},"data":[{"model_name":"new","model_ratio":1,"enable_groups":["default"]}]}`}
	require.NoError(t, db.Create(&cat).Error)
	view, err := service.ReadSupplierCatalog(ch.Id, ref, "new")
	require.NoError(t, err)
	require.NoError(t, service.ReviewSupplierScope(service.SupplierScopeReview{ChannelID: ch.Id, KeyRef: ref, UpstreamModel: "new", CatalogDigest: view.Digest, Evidence: "scoped fixture", ExpiresAt: until, Groups: []service.SupplierGroupTerm{{Group: "default", Basis: "group_ratio"}}}, 1))
	require.NoError(t, db.Create(&model.SupplierCharge{ID: "paid-line", ChannelID: ch.Id, KeyRef: ref, UpstreamModel: "new", SupplierQuota: "2", SettlementGroup: "default"}).Error)
	require.NoError(t, db.Create(&model.ModelPricePolicy{PublicModel: "new", ServiceTier: "default", Enabled: true, MinimumMarginBPS: 2000}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "ModelPrice", Value: `{"new":1}`}).Error)
	return service.CatalogChange{ChannelID: ch.Id, Action: "add", Product: service.CatalogProduct{ID: "new", Version: "v1", Status: "on_sale", OfficialEvidence: "model card", DemandEvidence: "customer order", ValidUntil: until}, Binding: service.CatalogBinding{ChannelID: ch.Id, PublicModel: "new", UpstreamModel: "new", Version: "v1", Evidence: "model response", ValidUntil: until}, Reason: "approved product", ExpiresAt: until, Margins: map[string]service.CatalogMarginEvidence{"default": {RevenueFloor: decimal.NewFromInt(3), CostCeiling: decimal.NewFromInt(2), Evidence: "paid wallet and plan cohort bounds", InvoiceID: "paid-line"}}}
}

func TestCatalogChangesRevalidateListingAndRetirement(t *testing.T) {
	for _, engine := range []struct {
		name, dsn string
		kind      common.DatabaseType
	}{{"sqlite", "", common.DatabaseTypeSQLite}, {"mysql", "AUDIT_MYSQL_DSN", common.DatabaseTypeMySQL}, {"postgres", "AUDIT_POSTGRES_DSN", common.DatabaseTypePostgreSQL}} {
		t.Run(engine.name, func(t *testing.T) {
			dsn := os.Getenv(engine.dsn)
			if engine.dsn != "" && dsn == "" {
				t.Skip("isolated DSN required")
			}
			db, _ := newAuditTestDatabase(t, engine.name, dsn)
			db, _ = useTextRelayDatabase(t, db, engine.kind)
			require.NoError(t, db.AutoMigrate(&model.Ability{}))
			ch := &model.Channel{Key: "fixture", Models: "old", Group: "default", Status: common.ChannelStatusEnabled}
			settings := ch.GetOtherSettings()
			settings.UpstreamModelUpdateLastDetectedModels = []string{"new"}
			settings.UpstreamModelUpdateLastRemovedModels = []string{"old"}
			settings.UpstreamModelUpdateCheckEnabled = true
			ch.SetOtherSettings(settings)
			require.NoError(t, db.Create(ch).Error)
			require.NoError(t, ch.UpdateAbilities(nil))
			listing := catalogListingFixture(t, db, ch)
			margin := listing.Margins["default"]
			insufficient := margin
			insufficient.CostCeiling = insufficient.RevenueFloor
			listing.Margins["default"] = insufficient
			_, err := service.ReviewCatalogChange(listing, "", 1)
			require.ErrorContains(t, err, "insufficient cash margin")
			listing.Margins["default"] = margin
			preview, err := service.ReviewCatalogChange(listing, "", 1)
			require.NoError(t, err)
			_, err = service.ReviewCatalogChange(listing, preview.Digest, 1)
			require.NoError(t, err)
			single := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(single)
			ctx.Request = httptest.NewRequest("POST", "/api/channel/upstream_updates/apply", bytes.NewBufferString(fmt.Sprintf(`{"id":%d,"add_models":["new"]}`, ch.Id)))
			ApplyChannelUpstreamModelUpdates(ctx)
			var singleResult struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(single.Body.Bytes(), &singleResult))
			require.True(t, singleResult.Success, singleResult.Message)
			ch, err = model.GetChannelById(ch.Id, true)
			require.NoError(t, err)
			// When a removal review exists, stale review digest is still enforced before consuming it.
			removal := service.CatalogChange{ChannelID: ch.Id, Action: "remove", Product: service.CatalogProduct{ID: "old"}, Reason: "migration reviewed", ExpiresAt: listing.ExpiresAt}
			plan := model.SubscriptionPlan{Title: "paid group", Enabled: true, UpgradeGroup: "default"}
			require.NoError(t, db.Create(&plan).Error)
			impact, err := service.ReviewCatalogChange(removal, "", 1)
			require.NoError(t, err)
			require.Equal(t, []string{"default"}, impact.LastRouteGroups)
			require.Len(t, impact.Plans, 1)
			_, err = service.ReviewCatalogChange(removal, impact.Digest, 1)
			require.NoError(t, err)
			u := model.User{Username: "new-customer", Group: "default", Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&u).Error)
			sub := model.UserSubscription{UserId: u.Id, PlanId: plan.Id, Status: "active", EndTime: listing.ExpiresAt, UpgradeGroup: "default"}
			require.NoError(t, db.Create(&sub).Error)
			_, _, _, _, _, err = applyChannelUpstreamModelUpdates(ch, nil, nil, []string{"old"})
			require.ErrorContains(t, err, "catalog review changed")
			impact, err = service.ReviewCatalogChange(removal, "", 1)
			require.NoError(t, err)
			require.Contains(t, impact.UserIDs, u.Id)
			require.Equal(t, []int{sub.Id}, impact.SubscriptionIDs)
			_, err = service.ReviewCatalogChange(removal, impact.Digest, 1)
			require.NoError(t, err)
			_, _, _, _, _, err = applyChannelUpstreamModelUpdates(ch, nil, nil, []string{"old"})
			require.NoError(t, err)
			require.Equal(t, "new", ch.Models)
		})
	}
}

func TestSilentCatalogGuardianAutoOnboardRetireAndMarginRescue(t *testing.T) {
	for _, engine := range []struct {
		name, dsn string
		kind      common.DatabaseType
	}{
		{"sqlite", "", common.DatabaseTypeSQLite},
		{"mysql", "AUDIT_MYSQL_DSN", common.DatabaseTypeMySQL},
		{"postgres", "AUDIT_POSTGRES_DSN", common.DatabaseTypePostgreSQL},
	} {
		t.Run(engine.name, func(t *testing.T) {
			dsn := os.Getenv(engine.dsn)
			if engine.dsn != "" && dsn == "" {
				t.Skip("isolated DSN required")
			}
			db, _ := newAuditTestDatabase(t, engine.name, dsn)
			db, _ = useTextRelayDatabase(t, db, engine.kind)
			runSilentCatalogGuardianScenario(t, db)
		})
	}
}

func runSilentCatalogGuardianScenario(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(
		&model.Ability{},
		&model.Option{},
		&model.Model{},
		&model.Vendor{},
		&model.SupplierCatalog{},
		&model.UpstreamCostCalibration{},
	))
	model.InitOptionMap()

	// Configure basic_pool_models + premium_groups so newly onboarded models go exclusively to pro/turbo!
	// Include retired-model in basic_pool_models to verify auto-pruning once retired.
	require.NoError(t, model.UpdateOption("model_pool_setting.basic_pool_models", `["unchanged-basic","retired-model"]`))
	require.NoError(t, model.UpdateOption("model_pool_setting.premium_groups", `["pro","turbo"]`))
	require.NoError(t, model.UpdateOption("USDExchangeRate", "7.2"))
	t.Cleanup(func() {
		_ = model.UpdateOption("model_pool_setting.basic_pool_models", `[]`)
		_ = model.UpdateOption("model_pool_setting.premium_groups", `[]`)
		_ = model.UpdateOption("catalog_guardian.check_interval_minutes", ``)
		_ = model.UpdateOption("USDExchangeRate", "7.3")
	})

	// Verify legacy 720m env var is capped to 60m (and 360m for calibration) without editing .env
	t.Setenv("CHANNEL_UPSTREAM_MODEL_UPDATE_TASK_INTERVAL_MINUTES", "720")
	t.Setenv("PRICING_CALIBRATION_INTERVAL_MINUTES", "720")
	assert.Equal(t, 60, service.GetCatalogGuardianCheckIntervalMinutes(60))
	assert.Equal(t, 360, service.GetCatalogGuardianCalibrationIntervalMinutes(1440))

	modelsJSON := `{"data":[
		{"id":"unchanged-basic"},
		{"id":"gpt-6.2-astra-test"},
		{"id":"glm-5.4-test"},
		{"id":"gpt-image-2.6-flare-test"},
		{"id":"old-deprecated-model"},
		{"id":"doubao-seedance-video"}
	]}`
	domesticCostRatio := 0.50
	buildPricingPayload := func(glmRatio float64) string {
		return fmt.Sprintf(`{
			"success": true,
			"currency": "USD",
			"vendors": [
				{"id": 10, "name": "OpenAI", "icon": "OpenAI"},
				{"id": 20, "name": "Zhipu", "icon": "Zhipu"}
			],
			"reference_pricing": {
				"models": {
					"unchanged-basic": {"default": {"wallet_effective_ratio": 0.05}},
					"gpt-6.2-astra-test": {"default": {"wallet_effective_ratio": 0.0412}},
					"glm-5.4-test": {"default": {"wallet_effective_ratio": %g}},
					"gpt-image-2.6-flare-test": {"default": {"wallet_effective_ratio": 0.00588}}
				}
			},
			"data": [
				{
					"model_name": "unchanged-basic",
					"vendor_id": 10,
					"supported_endpoint_types": ["openai"],
					"quota_type": 0,
					"model_ratio": 1.0,
					"completion_ratio": 2.0
				},
				{
					"model_name": "gpt-6.2-astra-test",
					"vendor_id": 10,
					"description_translations": {"zhCN": "GPT-6.2 旗舰推理模型"},
					"icon": "OpenAI",
					"tags": "Reasoning,Agent",
					"supported_endpoint_types": ["openai", "openai-response"],
					"quota_type": 0,
					"billing_mode": "tiered_expr",
					"billing_expr": "tier(\"standard\", p * 2.5 + c * 15 + cr * 0.25 + cc12h * 0.625)"
				},
				{
					"model_name": "glm-5.4-test",
					"vendor_id": 20,
					"description_translations": {"zhCN": "智谱 GLM-5.4 编程模型"},
					"icon": "Zhipu",
					"tags": "Coding",
					"supported_endpoint_types": ["openai"],
					"quota_type": 0,
					"model_ratio": 0.5,
					"completion_ratio": 4.0
				},
				{
					"model_name": "gpt-image-2.6-flare-test",
					"vendor_id": 10,
					"description_translations": {"zhCN": "图像生成模型"},
					"supported_endpoint_types": ["image-generation"],
					"quota_type": 0,
					"billing_mode": "tiered_expr",
					"billing_expr": "tier(\"image\", fixed(1)) * image_count"
				},
				{
					"model_name": "old-deprecated-model",
					"vendor_id": 10,
					"tags": "Text,Deprecated",
					"supported_endpoint_types": ["openai"],
					"quota_type": 0,
					"model_ratio": 1.0,
					"completion_ratio": 1.0
				},
				{
					"model_name": "doubao-seedance-video",
					"vendor_id": 10,
					"supported_endpoint_types": ["openai-video"],
					"quota_type": 0,
					"model_ratio": 5.0,
					"completion_ratio": 1.0
				}
			]
		}`, glmRatio)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/pricing" {
			_, _ = w.Write([]byte(buildPricingPayload(domesticCostRatio)))
			return
		}
		_, _ = w.Write([]byte(modelsJSON))
	}))
	defer server.Close()

	// Seed retail prices for existing local models
	snap0, err := model.GetModelPricingSnapshot([]string{"unchanged-basic", "retired-model"})
	require.NoError(t, err)
	require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{
		{ModelName: "unchanged-basic", ExpectedVersion: snap0.Entries[0].Version, Pricing: model.PricingValues{"ModelRatio": 1.0, "CompletionRatio": 2.0}},
		{ModelName: "retired-model", ExpectedVersion: snap0.Entries[1].Version, Pricing: model.PricingValues{"ModelRatio": 1.0, "CompletionRatio": 1.0}},
	}))
	require.NoError(t, db.Create(&model.Model{ModelName: "retired-model", Status: 1, NameRule: model.NameRuleExact}).Error)

	baseURL := server.URL
	ch := &model.Channel{
		Name:    "dddai-guardian-test",
		Type:    constant.ChannelTypeNewAPI,
		Key:     "sk-test-key",
		BaseURL: &baseURL,
		Status:  common.ChannelStatusEnabled,
		Group:   "default,pro,turbo",
		Models:  "unchanged-basic,retired-model",
	}
	settings := ch.GetOtherSettings()
	settings.UpstreamModelUpdateCheckEnabled = true
	ch.SetOtherSettings(settings)
	require.NoError(t, db.Create(ch).Error)
	require.NoError(t, ch.UpdateAbilities(nil))

	// Pass 1:
	// - Silently prices & onboards gpt-6.2-astra-test (0.6x anchor, cc12h stripped), glm-5.4-test (4.0 * 0.5 = 2.0x anchor = 75% margin), gpt-image-2.6-flare-test (per-call ModelPrice = $0.6)
	// - Auto-ignores Deprecated and openai-video-only models
	// - Marks retired-model strike 1 (not yet removed!)
	require.NoError(t, checkAndPersistChannelUpstreamModelUpdates(ch, &settings, true))

	reloaded, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{
		"unchanged-basic",
		"retired-model",
		"gpt-6.2-astra-test",
		"glm-5.4-test",
		"gpt-image-2.6-flare-test",
	}, reloaded.GetModels())
	assert.Contains(t, reloaded.GetOtherSettings().UpstreamModelUpdateIgnoredModels, "old-deprecated-model")
	assert.Contains(t, reloaded.GetOtherSettings().UpstreamModelUpdateIgnoredModels, "doubao-seedance-video")

	// Verify Option 2.A: newly auto-onboarded models are in pro & turbo ONLY, never in default!
	var abilities []model.Ability
	require.NoError(t, db.Where("channel_id = ?", ch.Id).Find(&abilities).Error)
	var defaultAbilities, proAbilities []string
	for _, ab := range abilities {
		switch ab.Group {
		case "default":
			defaultAbilities = append(defaultAbilities, ab.Model)
		case "pro":
			proAbilities = append(proAbilities, ab.Model)
		}
	}
	assert.ElementsMatch(t, []string{"unchanged-basic", "retired-model"}, defaultAbilities)
	assert.Contains(t, proAbilities, "gpt-6.2-astra-test")
	assert.Contains(t, proAbilities, "glm-5.4-test")
	assert.Contains(t, proAbilities, "gpt-image-2.6-flare-test")

	// Verify Model Plaza Chinese cards & vendors were created automatically
	var astraCard model.Model
	require.NoError(t, db.Where("model_name = ?", "gpt-6.2-astra-test").First(&astraCard).Error)
	assert.Equal(t, "GPT-6.2 旗舰推理模型", astraCard.Description)
	assert.Greater(t, astraCard.VendorID, 0)

	// Verify synthesized prices:
	// - gpt-6.2-astra-test: max(0.6, 4 * 0.0412) = 0.6 -> p * 1.5 + c * 9 + cr * 0.15 (cc12h stripped!)
	// - glm-5.4-test: max(0.6, 4 * 0.5) = 2.0 -> list p=$1, c=$4 -> retail p=$2, c=$8
	// - gpt-image-2.6-flare-test: fixed(1) * 0.6 -> ModelPrice = 0.6
	pricedSnap, err := model.GetModelPricingSnapshot([]string{"gpt-6.2-astra-test", "glm-5.4-test", "gpt-image-2.6-flare-test"})
	require.NoError(t, err)
	priceByModel := make(map[string]model.PricingValues)
	for _, e := range pricedSnap.Entries {
		priceByModel[e.ModelName] = e.Effective
	}
	assert.Equal(t, `tier("standard", p * 1.5 + c * 9 + cr * 0.15)`, priceByModel["gpt-6.2-astra-test"]["billing_setting.billing_expr"])
	assert.Equal(t, `tier("standard", p * 2 + c * 8)`, priceByModel["glm-5.4-test"]["billing_setting.billing_expr"])
	assert.Equal(t, 0.6, priceByModel["gpt-image-2.6-flare-test"]["ModelPrice"])

	// Pass 2: retired-model hits strike 2 and is silently removed from channel + abilities + Model Plaza + basic_pool_models!
	settings2 := reloaded.GetOtherSettings()
	require.NoError(t, checkAndPersistChannelUpstreamModelUpdates(reloaded, &settings2, true))
	afterStrike2, err := model.GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.NotContains(t, afterStrike2.GetModels(), "retired-model")
	var retiredCardCount int64
	require.NoError(t, db.Model(&model.Model{}).Where("model_name = ?", "retired-model").Count(&retiredCardCount).Error)
	assert.Zero(t, retiredCardCount)
	var basicPoolOpt model.Option
	require.NoError(t, db.Where(clause.Eq{Column: clause.Column{Name: "key"}, Value: "model_pool_setting.basic_pool_models"}).First(&basicPoolOpt).Error)
	assert.NotContains(t, basicPoolOpt.Value, "retired-model")
	assert.Contains(t, basicPoolOpt.Value, "unchanged-basic")
	assert.Equal(t, []string{"unchanged-basic"}, ratio_setting.GetModelPoolSetting().BasicPoolModels)

	// Margin Rescue (Option 1.A) + Multi-Scenario (>200k long context, per-call/token mismatch, and backup channel FX hike):
	// 1) Simulate upstream raising glm-5.4-test cost ratio from 0.50 -> 0.80
	// 2) Add a second enabled backup channel (with UpstreamModelUpdateCheckEnabled=false!) exposing:
	//    - claude-longctx-test (75% margin at 10k, but underpriced at 300k long context)
	//    - gemini-flash-img-mismatch (upstream fixed(1) * 0.15 list / 0.02206 cost, but OB mistakenly configured as token expr p*0.3+c*1.8)
	//    - fx-hiked-model on a non-reference_pricing backup channel whose /api/status reports usd_exchange_rate = 10.8 (1.5x OB's 7.2)
	domesticCostRatio = 0.80

	backupPricingJSON := `{
		"success": true,
		"currency": "USD",
		"group_ratio": {"default": 1.0},
		"data": [
			{
				"model_name": "fx-hiked-model",
				"supported_endpoint_types": ["openai"],
				"enable_groups": ["default"],
				"quota_type": 0,
				"model_ratio": 1.0,
				"completion_ratio": 1.0
			},
			{
				"model_name": "claude-longctx-test",
				"supported_endpoint_types": ["anthropic"],
				"enable_groups": ["default"],
				"quota_type": 0,
				"billing_mode": "tiered_expr",
				"billing_expr": "len <= 200000 ? tier(\"std\", p * 1 + c * 5) : tier(\"long\", p * 3 + c * 15)"
			},
			{
				"model_name": "gemini-flash-img-mismatch",
				"supported_endpoint_types": ["gemini", "openai"],
				"enable_groups": ["default"],
				"quota_type": 0,
				"billing_mode": "tiered_expr",
				"billing_expr": "tier(\"image\", fixed(0.15)) * image_count"
			}
		]
	}`
	backupServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/status" {
			// 10.8 / 7.2 = 1.5x FX cost multiplier!
			_, _ = w.Write([]byte(`{"success":true,"data":{"usd_exchange_rate":10.8}}`))
			return
		}
		_, _ = w.Write([]byte(backupPricingJSON))
	}))
	defer backupServer.Close()

	// Seed intentionally flawed OB retail prices for those 3 models:
	// - fx-hiked-model: 4.0x nominal ($8/$8 -> ModelRatio=4.0), which would be 75% without FX hike, but with 1.5x FX cost ($3) is only 62.5% < 70%!
	// - claude-longctx-test: 83% margin at 10k (p*6+c*30 vs cost 1.5*(p*1+c*5)), but flat across >200k so at 300k cost is 1.5*(p*3+c*15)=p*4.5+c*22.5 -> margin 25% < 70%!
	// - gemini-flash-img-mismatch: upstream per-call cost 1.5 * $0.15 = $0.225/call, while OB has token expr p*0.3+c*1.8 ($0.0024/call -> negative margin!)
	snapExtra, err := model.GetModelPricingSnapshot([]string{"fx-hiked-model", "claude-longctx-test", "gemini-flash-img-mismatch"})
	require.NoError(t, err)
	require.NoError(t, model.UpdateModelPricing([]model.ModelPricingChange{
		{
			ModelName:       "fx-hiked-model",
			ExpectedVersion: snapExtra.Entries[0].Version,
			Pricing:         model.PricingValues{"ModelRatio": 4.0, "CompletionRatio": 1.0},
		},
		{
			ModelName:       "claude-longctx-test",
			ExpectedVersion: snapExtra.Entries[1].Version,
			Pricing: model.PricingValues{
				"billing_setting.billing_mode": "tiered_expr",
				"billing_setting.billing_expr": `tier("flat", p * 6 + c * 30)`,
			},
		},
		{
			ModelName:       "gemini-flash-img-mismatch",
			ExpectedVersion: snapExtra.Entries[2].Version,
			Pricing: model.PricingValues{
				"billing_setting.billing_mode": "tiered_expr",
				"billing_setting.billing_expr": `tier("standard", p * 0.3 + c * 1.8)`,
			},
		},
	}))

	backupURL := backupServer.URL
	backupCh := &model.Channel{
		Name:    "backup-upstream-no-autosync",
		Type:    constant.ChannelTypeNewAPI,
		Key:     "sk-backup-key",
		BaseURL: &backupURL,
		Status:  common.ChannelStatusEnabled,
		Group:   "pro",
		Models:  "fx-hiked-model,claude-longctx-test,gemini-flash-img-mismatch",
	}
	// Deliberately leave UpstreamModelUpdateCheckEnabled = false on backup channel!
	require.NoError(t, db.Create(backupCh).Error)
	require.NoError(t, backupCh.UpdateAbilities(nil))

	sheet, err := service.ReconcileAllChannelsCostAndMargin(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 4, sheet.AutoRepricedCount)
	assert.GreaterOrEqual(t, sheet.MinNominalMargin, 75.0)

	rescuedSnap, err := model.GetModelPricingSnapshot([]string{
		"glm-5.4-test",
		"fx-hiked-model",
		"claude-longctx-test",
		"gemini-flash-img-mismatch",
	})
	require.NoError(t, err)
	rescuedByModel := make(map[string]model.PricingValues)
	for _, e := range rescuedSnap.Entries {
		rescuedByModel[e.ModelName] = e.Effective
	}
	// 1) glm-5.4-test: 4.0 * 0.80 = 3.2x list price -> p = $1 * 3.2 = 3.2, c = $4 * 3.2 = 12.8
	assert.Equal(t, `tier("standard", p * 3.2 + c * 12.8)`, rescuedByModel["glm-5.4-test"]["billing_setting.billing_expr"])
	// 2) fx-hiked-model: 4.0 * 1.5 (FX) = 6.0x list ($2/1M -> $12/1M)
	assert.Equal(t, `tier("standard", p * 12 + c * 12)`, rescuedByModel["fx-hiked-model"]["billing_setting.billing_expr"])
	// 3) claude-longctx-test: >200k tier now properly scaled by 4.0 * 1.5 = 6.0x (p*18 + c*90)
	assert.Contains(t, rescuedByModel["claude-longctx-test"]["billing_setting.billing_expr"], `tier("long", p * 18 + c * 90)`)
	// 4) gemini-flash-img-mismatch: converted from bleeding token expr to per-call ModelPrice = 0.15 * 6.0 = $0.9
	assert.Equal(t, 0.9, rescuedByModel["gemini-flash-img-mismatch"]["ModelPrice"])

	// Manual Direct Edit Unblocked: admin can manually add an already-priced model or remove a model without CatalogChangeApproval,
	// while adding an unpriced model is blocked by EnsureModelHasEffectiveRetailPrice!
	unpricedEdit := *afterStrike2
	unpricedEdit.Models = afterStrike2.Models + ",totally-unpriced-freebie"
	require.ErrorContains(t, unpricedEdit.UpdateReviewed(service.ReviewDirectChannelEdit), "no valid retail price configured")
}
