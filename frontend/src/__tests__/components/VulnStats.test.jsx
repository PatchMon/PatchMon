import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import VulnStats from "../../components/vulnerabilities/VulnStats";

const summary = (totals) => ({ risk: { score: 40 }, totals });

describe("VulnStats", () => {
	it("shows how many CVEs await a distro fix beside Open CVEs", () => {
		render(
			<VulnStats
				summary={summary({ cves: 1501, unconfirmed: 210 })}
				goTo={vi.fn()}
			/>,
		);
		expect(screen.getByText("+210 awaiting distro fix")).toBeInTheDocument();
	});

	it("shows no suffix when nothing awaits a distro fix", () => {
		render(
			<VulnStats
				summary={summary({ cves: 12, unconfirmed: 0 })}
				goTo={vi.fn()}
			/>,
		);
		expect(screen.queryByText(/awaiting distro fix/)).not.toBeInTheDocument();
	});
});
