import { describe, expect, it } from "vitest";
import { licenseErrorMessage } from "../../utils/license";

describe("licenseErrorMessage", () => {
	it("explains that trials are switched off rather than refused", () => {
		const error = {
			response: {
				data: {
					error: "Trials are not available right now.",
					code: "trial_service_unavailable",
				},
			},
		};
		expect(licenseErrorMessage(error, "fallback")).toBe(
			"Trials are not available right now. Try again later, or contact us.",
		);
	});

	it("explains that the licence service is down rather than refusing", () => {
		const error = {
			response: { data: { error: "x", code: "license_service_unavailable" } },
		};
		expect(licenseErrorMessage(error, "fallback")).toBe(
			"The PatchMon licence service is not available right now. Try again later.",
		);
	});

	it("says another licence change is in progress", () => {
		const error = {
			response: {
				status: 409,
				data: { error: "x", code: "provision_in_progress" },
			},
		};
		expect(licenseErrorMessage(error, "fallback")).toBe(
			"Another licence change is in progress. Try again in a moment.",
		);
	});
});
