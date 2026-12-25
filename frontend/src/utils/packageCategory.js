export const MAC_PACKAGE_SOURCE_LABELS = {
	"app-store": "App Store",
	formula: "Homebrew",
	cask: "Homebrew cask",
	"macos-update": "macOS update",
};

export const packageCategoryLabel = (category) =>
	MAC_PACKAGE_SOURCE_LABELS[(category || "").toLowerCase()] || category;
