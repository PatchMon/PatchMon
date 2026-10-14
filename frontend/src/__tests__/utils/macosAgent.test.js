import { describe, expect, it } from "vitest";
import {
	enrolmentDeepLink,
	formatCountdown,
	isMacOSHost,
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
