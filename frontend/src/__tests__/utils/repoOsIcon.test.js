import { describe, expect, it } from "vitest";
import { getOSIcon } from "../../utils/osIcons.jsx";
import { getRepoOsInfo } from "../../utils/repoOsIcon";

const info = (repo_type, extra = {}) => getRepoOsInfo({ repo_type, ...extra });

describe("getRepoOsInfo", () => {
	it("maps package manager types to a family", () => {
		expect(info("apk").osType).toBe("alpine");
		expect(info("pacman").osType).toBe("arch");
		expect(info("freebsd").osType).toBe("freebsd");
		expect(info("windows-update").osType).toBe("windows");
		expect(info("wsus").osType).toBe("windows");
	});

	it("defaults deb to the Debian family and rpm to generic Linux", () => {
		expect(info("deb")).toEqual({
			osType: "debian",
			label: "Debian family (deb)",
		});
		expect(info("deb-src").label).toBe("Debian family (deb-src)");
		expect(info("rpm").osType).toBe("linux");
	});

	it("uses url and distribution hints within the matching type", () => {
		expect(
			info("deb", { url: "http://archive.ubuntu.com/ubuntu" }).osType,
		).toBe("ubuntu");
		expect(
			info("deb", { url: "https://enterprise.proxmox.com/debian/pve" }).osType,
		).toBe("proxmox");
		expect(info("deb", { url: "http://deb.debian.org/debian" }).osType).toBe(
			"debian",
		);
		expect(info("rpm", { url: "https://dl.rockylinux.org/pub/rocky" })).toEqual(
			{ osType: "rocky", label: "Rocky Linux (rpm)" },
		);
		expect(info("rpm", { name: "fedora-updates" }).osType).toBe("fedora");
		expect(info("pacman", { url: "https://mirror.manjaro.org" }).osType).toBe(
			"manjaro",
		);
	});

	it("does not mistake archive for arch or apply cross-type hints", () => {
		expect(info("deb", { url: "http://archive.example.org" }).osType).toBe(
			"debian",
		);
		expect(info("apk", { url: "http://ubuntu.example.org" }).osType).toBe(
			"alpine",
		);
	});

	it("falls back to a neutral icon for unknown types", () => {
		expect(info("something")).toEqual({
			osType: null,
			label: "Unknown platform",
		});
		expect(getRepoOsInfo(undefined).osType).toBeNull();
	});

	it("produces osTypes that getOSIcon resolves to distinct icons", () => {
		const generic = getOSIcon(null);
		for (const t of ["deb", "rpm", "apk", "pacman", "freebsd", "wsus"]) {
			expect(getOSIcon(info(t).osType)).not.toBe(generic);
		}
		expect(getOSIcon(info("nope").osType)).toBe(generic);
	});
});
