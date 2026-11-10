import { describe, expect, it } from "vitest";
import {
	brewMetadata,
	deprecatedOnMacsHint,
	enrolmentDeepLink,
	formatCountdown,
	isMacOSHost,
	isMasSkipReason,
	macPackageSource,
	macRowSource,
	onlyMacHostRow,
	packageCategoryLabel,
	parseSkippedFromOutput,
	possibleAppStoreUpdate,
	safeHomepage,
} from "../../utils/macosAgent";

describe("isMacOSHost", () => {
	it.each([
		[{ expected_platform: "macos" }, true],
		[{ expected_platform: "darwin" }, true],
		[{ os_type: "macOS" }, true],
		[{ os_type: "Mac OS X" }, true],
		[{ package_manager: "macos" }, true],
		[{ expected_platform: "linux", os_type: "Ubuntu" }, false],
		[{ os_type: "Mageia" }, false],
		[{ expected_platform: "freebsd" }, false],
		[null, false],
	])("%o -> %s", (host, expected) => {
		expect(isMacOSHost(host)).toBe(expected);
	});
});

describe("formatCountdown", () => {
	it("formats minutes and zero-padded seconds", () => {
		expect(formatCountdown(5 * 60 * 1000)).toBe("5:00");
		expect(formatCountdown(61_500)).toBe("1:02");
		expect(formatCountdown(9_000)).toBe("0:09");
	});

	it("never goes negative", () => {
		expect(formatCountdown(-1000)).toBe("0:00");
	});
});

describe("enrolmentDeepLink", () => {
	it("URL-encodes the code", () => {
		expect(enrolmentDeepLink("ab+c/d=")).toBe(
			"patchmon-agent://enrol?code=ab%2Bc%2Fd%3D",
		);
	});
});

describe("macPackageSource", () => {
	it("recognises only the macOS categories", () => {
		expect(macPackageSource({ category: "app-store" })).toBe("app-store");
		expect(macPackageSource({ category: "formula" })).toBe("formula");
		expect(macPackageSource({ category: "cask" })).toBe("cask");
		expect(macPackageSource({ category: "macos-update" })).toBe("macos-update");
		expect(macPackageSource({ category: "Windows Update" })).toBeNull();
		expect(macPackageSource({ category: "" })).toBeNull();
	});

	it("labels known categories and passes others through", () => {
		expect(packageCategoryLabel("cask")).toBe("Homebrew cask");
		expect(packageCategoryLabel("libs")).toBe("libs");
	});
});

describe("possibleAppStoreUpdate", () => {
	const app = { name: "Keynote" };

	it("flags a differing version that is not marked outdated", () => {
		expect(
			possibleAppStoreUpdate(app, {
				osType: "macOS",
				category: "app-store",
				currentVersion: "14.4",
				availableVersion: "15.4",
				needsUpdate: false,
			}),
		).toBe("15.4");
	});

	it("ignores real updates, equal versions and other sources", () => {
		const row = {
			osType: "macOS",
			category: "app-store",
			currentVersion: "10.4.4",
			availableVersion: "10.4.5",
			needsUpdate: true,
		};
		expect(possibleAppStoreUpdate(app, row)).toBeNull();
		expect(
			possibleAppStoreUpdate(app, {
				osType: "macOS",
				category: "app-store",
				currentVersion: "15.4",
				availableVersion: "15.4",
				needsUpdate: false,
			}),
		).toBeNull();
		expect(
			possibleAppStoreUpdate(
				{},
				{ ...row, category: "formula", needsUpdate: false },
			),
		).toBeNull();
	});
});

describe("safeHomepage", () => {
	it("allows only http and https", () => {
		expect(safeHomepage("https://brew.sh")).toBe("https://brew.sh/");
		expect(safeHomepage("http://example.com/x")).toBe("http://example.com/x");
		expect(safeHomepage("javascript:alert(1)")).toBeNull();
		expect(safeHomepage("file:///etc/passwd")).toBeNull();
		expect(safeHomepage("not a url")).toBeNull();
		expect(safeHomepage(undefined)).toBeNull();
	});
});

describe("brewMetadata", () => {
	it("is empty for packages without brew fields", () => {
		expect(brewMetadata({ name: "openssl" })).toEqual({
			deprecated: false,
			disabled: false,
			deprecationReason: "",
			autoUpdates: false,
			isDependency: false,
			homepage: null,
		});
	});

	it("reads only host-row fields and treats only installedOnRequest false as a dependency", () => {
		const meta = brewMetadata(
			{
				category: "formula",
				deprecated: true,
				homepage: "https://pkg.example",
			},
			{
				osType: "macOS",
				category: "formula",
				deprecated: false,
				installedOnRequest: false,
				homepage: "https://a.example",
			},
		);
		expect(meta.deprecated).toBe(false);
		expect(meta.isDependency).toBe(true);
		expect(meta.homepage).toBe("https://a.example/");
	});

	it("reads snake_case host_packages fields", () => {
		const meta = brewMetadata(
			{ category: "formula" },
			{
				hosts: { os_type: "macOS" },
				category: "formula",
				deprecated: true,
				deprecation_reason: "unmaintained",
				auto_updates: true,
			},
		);
		expect(meta.deprecated).toBe(true);
		expect(meta.deprecationReason).toBe("unmaintained");
		expect(meta.autoUpdates).toBe(true);
	});

	it("ignores package-level fields on non-macOS host rows", () => {
		const meta = brewMetadata(
			{ category: "formula", deprecated: true, homepage: "https://a.example" },
			{ osType: "Ubuntu", category: "formula" },
		);
		expect(meta.deprecated).toBe(false);
		expect(meta.homepage).toBeNull();
	});
});

describe("macRowSource", () => {
	it("uses the macOS host row category only", () => {
		expect(
			macRowSource(
				{ category: "net" },
				{ osType: "macOS", category: "formula" },
			),
		).toBe("formula");
		expect(
			macRowSource({ category: "formula" }, { osType: "macOS" }),
		).toBeNull();
		expect(
			macRowSource({}, { osType: "Debian", category: "formula" }),
		).toBeNull();
		expect(macRowSource({ category: "formula" }, undefined)).toBeNull();
	});
});

describe("deprecatedOnMacsHint", () => {
	it("only renders for a positive count", () => {
		expect(deprecatedOnMacsHint({ deprecated_host_count: 0 })).toBeNull();
		expect(deprecatedOnMacsHint({})).toBeNull();
		expect(deprecatedOnMacsHint({ deprecated_host_count: 1 })).toBe(
			"Deprecated on 1 Mac",
		);
		expect(deprecatedOnMacsHint({ deprecated_host_count: 3 })).toBe(
			"Deprecated on 3 Macs",
		);
	});
});

describe("onlyMacHostRow", () => {
	it("returns a row only when every host row is a Mac", () => {
		const mac = { osType: "macOS", category: "formula" };
		expect(onlyMacHostRow([mac, { osType: "macOS" }])).toBe(mac);
		expect(onlyMacHostRow([mac, { osType: "Ubuntu" }])).toBeUndefined();
		expect(onlyMacHostRow([])).toBeUndefined();
		expect(onlyMacHostRow(undefined)).toBeUndefined();
	});
});

describe("parseSkippedFromOutput", () => {
	it("extracts each skipped package once with its reason", () => {
		const output = [
			"Resolving packages against the current inventory...",
			"PATCHMON: skipped Keynote: update via the App Store (mas not installed or not signed in)",
			"PATCHMON: installed wget 1.25.0",
			"PATCHMON: skipped macOS Tahoe 26.1: needs a restart\r",
			"PATCHMON: skipped Keynote: duplicate",
		].join("\n");
		expect(parseSkippedFromOutput(output)).toEqual([
			{
				name: "Keynote",
				reason: "update via the App Store (mas not installed or not signed in)",
			},
			{ name: "macOS Tahoe 26.1", reason: "needs a restart" },
		]);
		expect(parseSkippedFromOutput(null)).toEqual([]);
	});

	it("recognises the mas reason", () => {
		expect(
			isMasSkipReason(
				"update via the App Store (mas not installed or not signed in)",
			),
		).toBe(true);
		expect(
			isMasSkipReason(
				"App Store updates need the latest PatchMon Agent package installed",
			),
		).toBe(true);
		expect(
			isMasSkipReason(
				"App Store updates need an administrator logged in at the Mac",
			),
		).toBe(true);
		expect(isMasSkipReason("mas update failed: exit status 1")).toBe(true);
		expect(isMasSkipReason("needs a restart")).toBe(false);
	});
});
