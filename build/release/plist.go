package main

import (
	"bytes"
	"html"
)

// infoPlist is the Info.plist of a tool's bundle (docs/release-design.md §5).
// Only turbine declares a URL type: pmpwrk handles no links.
func infoPlist(tool, id, ver string) []byte {
	var b bytes.Buffer
	e := html.EscapeString
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key>
	<string>` + e(tool) + `</string>
	<key>CFBundleDisplayName</key>
	<string>` + e(tool) + `</string>
	<key>CFBundleIdentifier</key>
	<string>` + e(id) + `</string>
	<key>CFBundleExecutable</key>
	<string>` + e(tool) + `</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>` + e(ver) + `</string>
	<key>CFBundleVersion</key>
	<string>` + e(ver) + `</string>
	<key>CFBundleIconFile</key>
	<string>app</string>
	<key>LSUIElement</key>
	<true/>
	<key>NSHighResolutionCapable</key>
	<true/>
`)
	if tool == "turbine" {
		b.WriteString(`	<key>CFBundleURLTypes</key>
	<array>
		<dict>
			<key>CFBundleURLName</key>
			<string>NZBLNK</string>
			<key>CFBundleURLSchemes</key>
			<array>
				<string>nzblnk</string>
			</array>
		</dict>
	</array>
`)
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes()
}
