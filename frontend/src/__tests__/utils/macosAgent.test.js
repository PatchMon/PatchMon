import { describe, expect, it } from "vitest";
import {
	brewMetadata,
	enrolmentDeepLink,
	formatCountdown,
	isMacOSHost,
	macPackageSource,
	packageCategoryLabel,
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
	const app = { category: "app-store", name: "Keynote" };

	it("flags a differing version that is not marked outdated", () => {
		expect(
			possibleAppStoreUpdate(app, {
				currentVersion: "14.4",
				availableVersion: "15.4",
				needsUpdate: false,
			}),
		).toBe("15.4");
	});

	it("ignores real updates, equal versions and other sources", () => {
		const row = {
			currentVersion: "10.4.4",
			availableVersion: "10.4.5",
			needsUpdate: true,
		};
		expect(possibleAppStoreUpdate(app, row)).toBeNull();
		expect(
			possibleAppStoreUpdate(app, {
				currentVersion: "15.4",
				availableVersion: "15.4",
				needsUpdate: false,
			}),
		).toBeNull();
		expect(
			possibleAppStoreUpdate(
				{ category: "formula" },
				{ ...row, needsUpdate: false },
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

	it("prefers the host row and treats only installed_on_request false as a dependency", () => {
		const meta = brewMetadata(
			{
				deprecated: true,
				homepage: "https://a.example",
				installed_on_request: true,
			},
			{ installed_on_request: false },
		);
		expect(meta.deprecated).toBe(true);
		expect(meta.isDependency).toBe(true);
		expect(meta.homepage).toBe("https://a.example/");
	});
});
