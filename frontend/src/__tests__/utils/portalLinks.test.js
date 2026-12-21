import { describe, expect, it } from "vitest";
import { portalLink } from "../../utils/portalLinks";

const settings = { client_portal_url: "https://portal.example.invalid/" };
const GO = "https://portal.example.invalid/patchmon/go";

describe("portalLink", () => {
	it.each([
		["addPacks", "add-packs"],
		["paymentMethods", "payment-methods"],
		["invoices", "invoices"],
		["supportPlans", "support-plans"],
		["raiseRequest", "raise-request"],
	])("maps %s to %s", (screen, path) => {
		expect(portalLink(settings, screen)).toBe(`${GO}/${path}`);
	});

	it("sends one identifier: the licence before the install", () => {
		expect(
			portalLink(settings, "addPacks", { licenceId: "l 1", installId: "i1" }),
		).toBe(`${GO}/add-packs?licence=l+1`);
		expect(portalLink(settings, "addPacks", { installId: "i1" })).toBe(
			`${GO}/add-packs?install=i1`,
		);
	});

	it.each([
		["addPacks", "add-packs"],
		["paymentMethods", "payment-methods"],
		["invoices", "invoices"],
		["supportPlans", "support-plans?install=i1"],
		["raiseRequest", "raise-request"],
	])("on an unregistered server, links %s to %s", (screen, path) => {
		expect(
			portalLink(settings, screen, { state: "unlicensed", installId: "i1" }),
		).toBe(`${GO}/${path}`);
	});

	it("opens support plans without an ID when an unregistered server's is not known", () => {
		expect(portalLink(settings, "supportPlans", { state: "unlicensed" })).toBe(
			`${GO}/support-plans`,
		);
	});

	it("sends no identifier on Cloud when the workspace host is unknown", () => {
		expect(
			portalLink(settings, "invoices", {
				cloud: true,
				workspaceHost: "",
				installId: "i1",
			}),
		).toBe(`${GO}/invoices`);
	});

	it("sends only the workspace hostname on Cloud", () => {
		expect(
			portalLink(settings, "invoices", {
				cloud: true,
				workspaceHost: "acme.cloud.example.invalid",
				licenceId: "l1",
				installId: "i1",
			}),
		).toBe(`${GO}/invoices?workspace=acme.cloud.example.invalid`);
	});

	it("falls back to the default portal and refuses an unknown screen", () => {
		expect(portalLink({ client_portal_url: "http://x" }, "invoices")).toBe(
			"https://portal.patchmon.net/patchmon/go/invoices",
		);
		expect(() => portalLink(settings, "nope")).toThrow("nope");
	});
});
