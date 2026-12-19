import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import LicenceLimitLink from "../../components/vulnerabilities/LicenceLimitLink";
import { limitReasonText } from "../../utils/vulnApi";

const auth = vi.hoisted(() => ({ entitlements: {} }));
const settings = vi.hoisted(() => ({ value: {} }));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth }));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));

const renderLink = () =>
	render(
		<MemoryRouter>
			<LicenceLimitLink />
		</MemoryRouter>,
	);

describe("licence limit messages", () => {
	beforeEach(() => {
		auth.entitlements = {};
		settings.value = {};
	});

	it("uses the licence's limit value and says what to do next", () => {
		expect(limitReasonText("host_limit", 40)).toBe(
			"Your licence covers 40 hosts including Macs. Add a pack to cover more.",
		);
		expect(limitReasonText("daily_limit", 1)).toBe(
			"Your licence allows 1 CVE scan per host a day. The next scan runs tomorrow.",
		);
		expect(limitReasonText("offline")).toBe("agent offline");
	});

	it("points an unlicensed self-hosted install at Get a licence", () => {
		auth.entitlements = { state: "unlicensed", cloud: false };
		renderLink();
		expect(screen.getByRole("link", { name: "Get a licence" })).toHaveAttribute(
			"href",
			"/settings/licence",
		);
	});

	it("points a licensed install at the portal", () => {
		auth.entitlements = { state: "active", cloud: false };
		settings.value = { client_portal_url: "https://portal.example.invalid/" };
		renderLink();
		const link = screen.getByRole("link", { name: "Open the PatchMon portal" });
		expect(link).toHaveAttribute("href", "https://portal.example.invalid");
		expect(link).toHaveAttribute("target", "_blank");
	});

	it("points Cloud at the portal even when unlicensed", () => {
		auth.entitlements = { state: "unlicensed", cloud: true };
		renderLink();
		expect(
			screen.getByRole("link", { name: "Open the PatchMon portal" }),
		).toHaveAttribute("href", "https://portal.patchmon.net");
	});
});
