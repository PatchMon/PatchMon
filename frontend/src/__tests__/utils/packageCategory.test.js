import { describe, expect, it } from "vitest";
import { packageCategoryLabel } from "../../utils/packageCategory";

describe("packageCategoryLabel", () => {
	it("labels known categories and passes others through", () => {
		expect(packageCategoryLabel("cask")).toBe("Homebrew cask");
		expect(packageCategoryLabel("libs")).toBe("libs");
	});
});
