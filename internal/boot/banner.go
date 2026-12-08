// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/bitebait/otz/internal/enums"
)

const (
	bannerDivider  = 24
	bannerMinWidth = 64
	bannerMaxWidth = 72
)

func bannerLogo() [5]string {
	return [...]string{
		`   ___   _____   _____`,
		`  / _ \ |_   _| |__  /  `,
		` | | | |  | |     / /   `,
		` | |_| |  | |    / /_   `,
		`  \___/   |_|   /____|  `,
	}
}

func startupBanner() string {
	var settings []debug.BuildSetting
	if info, ok := debug.ReadBuildInfo(); ok {
		settings = info.Settings
	}
	return renderBanner(enums.Version(), runtime.Version(), settings)
}

func renderBanner(version, toolchain string, settings []debug.BuildSetting) string {
	revision, dirty := strings.CutSuffix(vcsBuildRevision(settings), "-dirty")
	var build string
	if revision != "" && revision != "revision unavailable" {
		build = bannerText(revision[:min(7, len(revision))], 7)
		if dirty {
			build += "-dirty"
		}
		build += ", "
	}

	const divider = "|  "
	const title = SoftwareName + " "
	const open, close = " (", ")"
	space := bannerMaxWidth - bannerDivider - len(divider+title+open+close) - len(build)
	toolchainSpace := min(max(3, len(toolchain)), space-8)
	version = bannerText(version, space-toolchainSpace)
	toolchain = bannerText(toolchain, space-len(version))
	metadata := [...]string{
		"",
		title + version + open + build + toolchain + close,
		"Protocol 8.60 (TFS 0.4) | " + runtime.GOOS + "/" + runtime.GOARCH,
		"By BiteBait & OTZ Contributors",
		"GPL-3.0 | github.com/bitebait/otz",
	}
	width := bannerMinWidth
	var out strings.Builder
	for i, logo := range bannerLogo() {
		out.WriteString(logo)
		if i != 0 {
			out.WriteString(divider)
			out.WriteString(metadata[i])
			width = max(width, len(logo)+len(divider)+len(metadata[i]))
		}
		out.WriteByte('\n')
	}
	out.WriteString(strings.Repeat("-", width))
	out.WriteByte('\n')
	return out.String()
}

func bannerText(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '?'
		}
		return r
	}, value)
	if len(value) > limit {
		return value[:limit-3] + "..."
	}
	return value
}
