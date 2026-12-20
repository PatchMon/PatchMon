export const DEFAULT_MACOS_SCOPE = Object.freeze({
	formulae: true,
	casks: true,
	app_store: true,
	system_updates: true,
});

export const MACOS_SCOPE_OPTIONS = [
	{ key: "formulae", label: "Homebrew formulae" },
	{
		key: "casks",
		label: "Homebrew casks",
		hint: "Apps that update themselves are skipped",
	},
	{
		key: "app_store",
		label: "App Store apps",
		hint: "Needs the PatchMon Agent package and an administrator signed in to the App Store",
	},
	{
		key: "system_updates",
		label: "macOS system updates",
		hint: "Updates that need a reboot install from System Settings or your MDM",
	},
];

export const isMacOSScopeValid = (scope) =>
	MACOS_SCOPE_OPTIONS.some((option) => !!scope?.[option.key]);

export const normaliseMacOSScope = (scope) =>
	Object.fromEntries(
		MACOS_SCOPE_OPTIONS.map((option) => [option.key, !!scope?.[option.key]]),
	);

export const macosPatchAllSummary = (scope) => {
	const s = scope || DEFAULT_MACOS_SCOPE;
	const chosen = MACOS_SCOPE_OPTIONS.filter((option) => s[option.key]).map(
		(option) => option.label,
	);
	if (chosen.length === 0) {
		return "Nothing selected. Choose at least one source to update.";
	}
	const list =
		chosen.length === 1
			? chosen[0]
			: `${chosen.slice(0, -1).join(", ")} and ${chosen[chosen.length - 1]}`;
	return `Updates ${list}. Apps that update themselves and macOS updates that need a reboot are skipped.`;
};
