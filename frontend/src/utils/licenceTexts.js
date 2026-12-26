const files = import.meta.glob(
	[
		"../../../LICENSE",
		"../../../LICENSE-ENTERPRISE",
		"../../../THIRD-PARTY-NOTICES",
	],
	{ query: "?url&no-inline", import: "default", eager: true },
);

export const SOURCE_URL = "https://github.com/PatchMon/PatchMon";

// LICENSE-ENTERPRISE exists only in the published source.
export const LICENCE_TEXTS = [
	{ file: "LICENSE", label: "PatchMon" },
	{ file: "LICENSE-ENTERPRISE", label: "Enterprise" },
	{ file: "THIRD-PARTY-NOTICES", label: "Third-party software" },
]
	.map((text) => ({ ...text, url: files[`../../../${text.file}`] }))
	.filter((text) => text.url);
