import { describe, expect, it } from "vitest";
import { getRemoteAccessTabs } from "../../utils/remoteAccessTabs";

describe("getRemoteAccessTabs", () => {
	it("hides Terminal from users without can_use_remote_access", () => {
		expect(getRemoteAccessTabs({ canUseRemoteAccess: false })).toEqual({
			terminal: false,
		});
	});

	it("shows Terminal to users with can_use_remote_access", () => {
		expect(getRemoteAccessTabs({ canUseRemoteAccess: true })).toEqual({
			terminal: true,
		});
	});
});
