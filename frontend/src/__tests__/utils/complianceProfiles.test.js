import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	pickComplianceProfile,
	profileTypeBadgeClass,
	profileTypeLabel,
	readStoredComplianceProfile,
	reportOnlyNote,
	storeComplianceProfile,
	windowsScannerNotice,
} from "../../utils/complianceProfiles";

const rhelProfiles = [
	{
		id: "anssi_bp28_enhanced",
		name: "ANSSI-BP-028 (enhanced)",
		type: "openscap",
		xccdf_id: "xccdf_org.ssgproject.content_profile_anssi_bp28_enhanced",
	},
	{
		id: "cis",
		name: "CIS Red Hat Enterprise Linux 9 Benchmark for Level 2 - Server",
		type: "openscap",
		xccdf_id: "xccdf_org.ssgproject.content_profile_cis",
	},
	{
		id: "cis_server_l1",
		name: "CIS Red Hat Enterprise Linux 9 Benchmark for Level 1 - Server",
		type: "openscap",
		xccdf_id: "xccdf_org.ssgproject.content_profile_cis_server_l1",
	},
];

const debianProfiles = [
	{
		id: "anssi_np_nt28_minimal",
		name: "ANSSI minimal",
		type: "openscap",
		xccdf_id: "xccdf_org.ssgproject.content_profile_anssi_np_nt28_minimal",
	},
	{
		id: "cis_level1_server",
		name: "CIS Level 1 Server",
		type: "openscap",
		xccdf_id: "xccdf_org.ssgproject.content_profile_cis_level1_server",
	},
];

describe("pickComplianceProfile", () => {
	it("defaults a RHEL host to CIS Level 1 Server, not the first profile", () => {
		expect(pickComplianceProfile(rhelProfiles)).toBe(
			"xccdf_org.ssgproject.content_profile_cis_server_l1",
		);
	});

	it("defaults a Debian host to CIS Level 1 Server", () => {
		expect(pickComplianceProfile(debianProfiles)).toBe(
			"xccdf_org.ssgproject.content_profile_cis_level1_server",
		);
	});

	it("keeps a remembered selection that is still offered", () => {
		expect(
			pickComplianceProfile(rhelProfiles, [
				"",
				"xccdf_org.ssgproject.content_profile_cis",
			]),
		).toBe("xccdf_org.ssgproject.content_profile_cis");
	});

	it("skips a remembered selection the host no longer offers", () => {
		expect(
			pickComplianceProfile(rhelProfiles, [
				"xccdf_org.ssgproject.content_profile_cis_level1_server",
			]),
		).toBe("xccdf_org.ssgproject.content_profile_cis_server_l1");
	});

	it("uses the host default profile, matching its short id", () => {
		expect(pickComplianceProfile(rhelProfiles, ["", "", "cis"])).toBe(
			"xccdf_org.ssgproject.content_profile_cis",
		);
	});

	it("keeps All Profiles when it was chosen", () => {
		expect(pickComplianceProfile(rhelProfiles, ["all"])).toBe("all");
	});

	it("prefers CIS Level 1 on a Mac", () => {
		expect(
			pickComplianceProfile([
				{ id: "800-53r5_moderate", xccdf_id: "800-53r5_moderate" },
				{ id: "cis_lvl1", xccdf_id: "cis_lvl1" },
			]),
		).toBe("cis_lvl1");
	});

	it("falls back to the first profile, then to All Profiles", () => {
		expect(pickComplianceProfile([{ id: "standard" }])).toBe("standard");
		expect(pickComplianceProfile([])).toBe("all");
	});
});

describe("stored compliance profile", () => {
	beforeEach(() => {
		const store = new Map();
		localStorage.getItem = vi.fn((k) => (store.has(k) ? store.get(k) : null));
		localStorage.setItem = vi.fn((k, v) => store.set(k, String(v)));
	});

	it("is remembered per host", () => {
		storeComplianceProfile(
			"host-a",
			"xccdf_org.ssgproject.content_profile_cis",
		);
		expect(readStoredComplianceProfile("host-a")).toBe(
			"xccdf_org.ssgproject.content_profile_cis",
		);
		expect(readStoredComplianceProfile("host-b")).toBe("");
	});

	it("reads as empty when storage is unavailable", () => {
		localStorage.getItem = vi.fn(() => {
			throw new Error("blocked");
		});
		expect(readStoredComplianceProfile("host-a")).toBe("");
	});
});

describe("windowsScannerNotice", () => {
	it.each([
		[undefined, null],
		[{ status: "ready", components: { "windows-baseline": "ready" } }, null],
		[
			{
				status: "error",
				message: "No baseline",
				components: { "windows-baseline": "unavailable" },
			},
			"No baseline",
		],
	])("for %j is %j", (status, want) => {
		expect(windowsScannerNotice(status)).toBe(want);
	});

	it("asks for an agent update when the agent does not know the scanner", () => {
		expect(
			windowsScannerNotice({
				status: "error",
				components: { openscap: "failed" },
			}),
		).toMatch(/Update the agent/);
	});
});

describe("profile types from a host", () => {
	it.each(["__proto__", "constructor", "toString"])(
		"%s is shown as plain text",
		(type) => {
			expect(profileTypeLabel(type)).toBe(type);
			expect(typeof profileTypeBadgeClass(type)).toBe("string");
			expect(reportOnlyNote(type)).toBeUndefined();
		},
	);
});
