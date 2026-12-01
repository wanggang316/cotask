package models

// ProjectIcons are the keys of the built-in icons of a project. The web app
// draws each with a Lucide icon and the iOS app with an SF Symbol; both keep
// the same list (packages/core/src/constants.ts, apps/ios Components.swift).
// An empty icon means no icon: the clients draw the color of the project.
var ProjectIcons = []string{
	"code", "web", "mobile", "server", "cloud", "data",
	"ai", "design", "docs", "book", "research", "bug",
	"security", "product", "marketing", "sales", "finance", "support",
	"team", "calendar", "goal", "game", "home", "star",
}

// ValidProjectIcon reports whether icon is empty or a built-in icon.
func ValidProjectIcon(icon string) bool {
	if icon == "" {
		return true
	}
	for _, k := range ProjectIcons {
		if k == icon {
			return true
		}
	}
	return false
}
