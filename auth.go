package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Microsoft / Xbox Live / Minecraft authentication (device code flow,
// public client, no secret). Client ID comes from settings (Azure app
// registration supplied by the owner); when empty the UI shows 未配置.

type MSSession struct {
	Name         string `json:"name"`
	UUID         string `json:"uuid"`
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken,omitempty"`
	SkinURL      string `json:"skinUrl,omitempty"`
	ExpiresAt    int64  `json:"expiresAt"`
}

var msSession *MSSession
var msLoginState = map[string]any{"status": "logged_out"}

func msSessionPath() string { return filepath.Join(dataDir, "microsoft-session.json") }

func loadMSSession() {
	b, err := os.ReadFile(msSessionPath())
	if err != nil {
		return
	}
	var s MSSession
	if json.Unmarshal(b, &s) == nil && s.Name != "" {
		msSession = &s
		msLoginState = map[string]any{"status": "logged_in", "name": s.Name, "uuid": s.UUID, "skinUrl": s.SkinURL}
	}
}

func saveMSSession() {
	if msSession == nil {
		os.Remove(msSessionPath())
		return
	}
	b, _ := json.Marshal(msSession)
	os.WriteFile(msSessionPath(), b, 0o600)
}

func postForm(u string, form url.Values) (map[string]any, error) {
	req, _ := http.NewRequest("POST", u, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	resp, err := dlClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(b))
	}
	return out, nil
}

func postJSON(u string, payload any, headers map[string]string) (map[string]any, int, error) {
	b, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", u, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := dlClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	json.Unmarshal(body, &out)
	return out, resp.StatusCode, nil
}

func getJSONAuth(u, token string) (map[string]any, int, error) {
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", userAgent)
	resp, err := dlClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	json.Unmarshal(body, &out)
	return out, resp.StatusCode, nil
}

// startMSLogin begins device-code flow and polls in background.
func startMSLogin() error {
	clientID := strings.TrimSpace(settings.AzureClientID)
	if clientID == "" {
		msLoginState = map[string]any{"status": "unconfigured", "message": "未配置 Azure Client ID，请在设置里填"}
		return fmt.Errorf("未配置 Azure Client ID")
	}
	out, err := postForm("https://login.microsoftonline.com/consumers/oauth2/v2.0/devicecode", url.Values{
		"client_id": {clientID},
		"scope":     {"XboxLive.signin offline_access"},
	})
	if err != nil {
		return err
	}
	deviceCode, _ := out["device_code"].(string)
	userCode, _ := out["user_code"].(string)
	verifyURL, _ := out["verification_uri"].(string)
	if verifyURL == "" {
		verifyURL = "https://www.microsoft.com/link"
	}
	interval := 5
	if v, ok := out["interval"].(float64); ok && v > 0 {
		interval = int(v)
	}
	expires := 900
	if v, ok := out["expires_in"].(float64); ok && v > 0 {
		expires = int(v)
	}
	if deviceCode == "" {
		return fmt.Errorf("微软设备码请求失败: %v", out)
	}
	copied := copyToClipboard(userCode) == nil
	opened := openURL(verifyURL) == nil
	msLoginState = map[string]any{"status": "waiting", "userCode": userCode, "verificationUri": verifyURL, "copied": copied, "opened": opened}
	logf("微软登录：代码已复制到剪贴板，浏览器已打开 %s", verifyURL)
	go pollMSLogin(clientID, deviceCode, interval, expires)
	return nil
}

// reopenMSLogin re-copies the pending user code and reopens the
// verification page (fallback button in the UI).
func reopenMSLogin() error {
	code, _ := msLoginState["userCode"].(string)
	verifyURL, _ := msLoginState["verificationUri"].(string)
	if code == "" {
		return fmt.Errorf("没有等待中的登录代码")
	}
	if verifyURL == "" {
		verifyURL = "https://www.microsoft.com/link"
	}
	if err := copyToClipboard(code); err != nil {
		return err
	}
	return openURL(verifyURL)
}

func pollMSLogin(clientID, deviceCode string, interval, expires int) {
	deadline := time.Now().Add(time.Duration(expires) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(time.Duration(interval) * time.Second)
		out, err := postForm("https://login.microsoftonline.com/consumers/oauth2/v2.0/token", url.Values{
			"client_id":   {clientID},
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"device_code": {deviceCode},
		})
		if err != nil {
			continue
		}
		if tok, ok := out["access_token"].(string); ok && tok != "" {
			refresh, _ := out["refresh_token"].(string)
			if err := completeMSLogin(tok, refresh); err != nil {
				msLoginState = map[string]any{"status": "error", "message": err.Error()}
				logf("[微软登录] %v", err)
			}
			return
		}
		if e, _ := out["error"].(string); e != "" && e != "authorization_pending" && e != "slow_down" {
			msLoginState = map[string]any{"status": "error", "message": e}
			return
		}
	}
	msLoginState = map[string]any{"status": "error", "message": "登录超时，请重试"}
}

// completeMSLogin: MS token -> Xbox Live -> XSTS -> Minecraft -> profile.
func completeMSLogin(msToken, refresh string) error {
	xbl, code, err := postJSON("https://user.auth.xboxlive.com/user/authenticate", map[string]any{
		"Properties": map[string]any{
			"AuthMethod": "RPS",
			"SiteName":   "user.auth.xboxlive.com",
			"RpsTicket":  "d=" + msToken,
		},
		"RelyingParty": "http://auth.xboxlive.com",
		"TokenType":    "JWT",
	}, nil)
	if err != nil || code != 200 {
		return fmt.Errorf("Xbox Live 认证失败 HTTP %d", code)
	}
	xblToken, _ := xbl["Token"].(string)
	xsts, code, err := postJSON("https://xsts.auth.xboxlive.com/xsts/authorize", map[string]any{
		"Properties": map[string]any{
			"SandboxId":  "RETAIL",
			"UserTokens": []string{xblToken},
		},
		"RelyingParty": "rp://api.minecraftservices.com/",
		"TokenType":    "JWT",
	}, nil)
	if err != nil || code != 200 {
		if xerr, ok := xsts["XErr"].(float64); ok {
			return fmt.Errorf("XSTS 失败（XErr %.0f），账号可能没有 Xbox 档案或地区受限", xerr)
		}
		return fmt.Errorf("XSTS 认证失败 HTTP %d", code)
	}
	xstsToken, _ := xsts["Token"].(string)
	uhs := ""
	if dc, ok := xsts["DisplayClaims"].(map[string]any); ok {
		if xui, ok := dc["xui"].([]any); ok && len(xui) > 0 {
			if m, ok := xui[0].(map[string]any); ok {
				uhs, _ = m["uhs"].(string)
			}
		}
	}
	mc, code, err := postJSON("https://api.minecraftservices.com/authentication/login_with_xbox", map[string]any{
		"identityToken": fmt.Sprintf("XBL3.0 x=%s;%s", uhs, xstsToken),
	}, nil)
	if err != nil || code != 200 {
		return fmt.Errorf("Minecraft 登录失败 HTTP %d", code)
	}
	mcToken, _ := mc["access_token"].(string)
	expiresIn := 86400
	if v, ok := mc["expires_in"].(float64); ok {
		expiresIn = int(v)
	}
	profile, code, err := getJSONAuth("https://api.minecraftservices.com/minecraft/profile", mcToken)
	if err != nil || code != 200 {
		return fmt.Errorf("这个微软账号没有 Minecraft 正版档案（HTTP %d）", code)
	}
	name, _ := profile["name"].(string)
	uuid, _ := profile["id"].(string)
	skin := ""
	if skins, ok := profile["skins"].([]any); ok && len(skins) > 0 {
		if m, ok := skins[0].(map[string]any); ok {
			skin, _ = m["url"].(string)
		}
	}
	if len(uuid) == 32 {
		uuid = uuid[0:8] + "-" + uuid[8:12] + "-" + uuid[12:16] + "-" + uuid[16:20] + "-" + uuid[20:32]
	}
	msSession = &MSSession{
		Name: name, UUID: uuid, AccessToken: mcToken, RefreshToken: refresh,
		SkinURL: skin, ExpiresAt: time.Now().Unix() + int64(expiresIn),
	}
	saveMSSession()
	msLoginState = map[string]any{"status": "logged_in", "name": name, "uuid": uuid, "skinUrl": skin}
	logf("微软正版登录成功：%s", name)
	return nil
}

func msLogout() {
	msSession = nil
	saveMSSession()
	msLoginState = map[string]any{"status": "logged_out"}
}
