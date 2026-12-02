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
	"folder", "file", "note", "database", "terminal", "braces",
	"git", "cpu", "browser", "monitor", "keyboard", "printer",
	"wifi", "link", "apps", "table", "org", "trend",
	"lab", "atom", "idea", "tools", "hammer", "ruler",
	"layers", "shapes", "puzzle", "brush", "pen", "eraser",
	"text", "image", "camera", "video", "film", "music",
	"mic", "volume", "education", "library", "newspaper", "bookmark",
	"tag", "checklist", "clipboard", "inbox", "archive", "mail",
	"chat", "phone", "send", "bell", "contact", "smile",
	"like", "heart", "health", "pill", "fitness", "bike",
	"eye", "explore", "scan", "lock", "key", "legal",
	"bank", "building", "store", "cart", "dollar", "percent",
	"hash", "ticket", "gift", "trophy", "crown", "gem",
	"flag", "pin", "location", "map", "signpost", "plane",
	"car", "truck", "clock", "timer", "alarm", "bolt",
	"flame", "sun", "sunrise", "moon", "night", "umbrella",
	"temperature", "leaf", "tree", "mountain", "bird", "paw",
	"coffee", "hand", "tap", "accessibility",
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
