import { SiDebian, SiLinux, SiProxmox } from "react-icons/si";
import { describe, expect, it } from "vitest";
import { getOSDisplayName, getOSIcon } from "../../utils/osIcons";

describe("Univention Corporate Server", () => {
	it("is named from the os_type the agent reports", () => {
		expect(getOSDisplayName("Univention Corporate Server")).toBe(
			"Univention Corporate Server",
		);
	});

	it("uses the generic Linux icon", () => {
		expect(getOSIcon("Univention Corporate Server")).toBe(SiLinux);
	});
});

describe("Proxmox", () => {
	it.each(["Proxmox VE", "Proxmox Backup Server", "Proxmox Mail Gateway"])(
		"shows %s with its own name and logo",
		(osType) => {
			expect(getOSDisplayName(osType)).toBe(osType);
			expect(getOSIcon(osType)).toBe(SiProxmox);
		},
	);

	it("leaves Debian alone", () => {
		expect(getOSIcon("Debian GNU/Linux")).toBe(SiDebian);
	});
});
