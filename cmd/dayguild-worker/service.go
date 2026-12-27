package main

import (
	"encoding/xml"
	"fmt"
	"path/filepath"
	"strings"
)

const unit = "dayguild-connect.service"
const macLabel = "com.teraniq.dayguild.connect"

func startupFile(platform, home, self, username, uid string) (string, string, error) {
	if !filepath.IsAbs(self) || strings.ContainsAny(self, "\n\r\x00") {
		return "", "", usage
	}
	switch platform {
	case "darwin":
		escape := func(value string) string {
			var text strings.Builder
			xml.EscapeText(&text, []byte(value))
			return text.String()
		}
		label := macLabel + "." + uid
		return "/Library/LaunchDaemons/" + label + ".plist", fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>UserName</key><string>%s</string>
<key>EnvironmentVariables</key><dict><key>HOME</key><string>%s</string></dict>
<key>ProgramArguments</key><array><string>%s</string><string>background</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ThrottleInterval</key><integer>30</integer>
</dict></plist>`, label, escape(username), escape(home), escape(self)), nil
	case "linux":
		path := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "%", "%%").Replace(self)
		return filepath.Join(home, ".config", "systemd", "user", unit), `[Unit]
Description=Dayguild Connect
[Service]
Type=exec
ExecStart=:"` + path + `" background
Restart=on-failure
RestartSec=30
[Install]
WantedBy=default.target
`, nil
	}
	return "", "", usage
}
