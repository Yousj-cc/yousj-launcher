package main

import "encoding/json"

// Remote config from https://yousj.cc/launcher-api/config.json
// Fallback built-in: our Osaka server only.
type RemoteServer struct {
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port"`
	Desc string `json:"desc"`
	Icon string `json:"icon,omitempty"`
}
type RemoteConfig struct {
	Servers       []RemoteServer `json:"servers"`
	Announcement  string         `json:"announcement"`
	LatestVersion string         `json:"latestVersion"`
	DownloadURL   string         `json:"downloadUrl,omitempty"` // installer exe
	PortableURL   string         `json:"portableUrl,omitempty"` // portable zip, used by auto-update
}

var remoteConfig = RemoteConfig{
	Servers:       []RemoteServer{{Name: "Yousj 服务器", Host: "yousj.cc", Port: 25565, Desc: "我们自己的服务器，离线可进"}},
	LatestVersion: "1.0.10",
}

func fetchRemoteConfig() {
	b, err := httpGet("https://yousj.cc/launcher-api/config.json")
	if err != nil {
		logf("远程配置拉取失败，用内置兜底: %v", err)
		return
	}
	var c RemoteConfig
	if json.Unmarshal(b, &c) == nil && len(c.Servers) > 0 {
		remoteConfig = c
		logf("远程配置已更新：%d 台服务器", len(c.Servers))
	}
}
