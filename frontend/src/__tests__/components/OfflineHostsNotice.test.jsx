import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import OfflineHostsNotice from "../../components/patching/OfflineHostsNotice";

describe("OfflineHostsNotice", () => {
	it("uses the singular when one of several hosts is offline", () => {
		render(
			<OfflineHostsNotice
				targets={[{ hostId: "h2", hostname: "db" }]}
				total={2}
			/>,
		);
		expect(screen.getByRole("status")).toHaveTextContent(
			"1 of 2 hosts is offline: db. Its run is queued and starts when the host reconnects.",
		);
	});

	it("uses the plural when several hosts are offline", () => {
		render(
			<OfflineHostsNotice
				targets={[
					{ hostId: "h2", hostname: "db" },
					{ hostId: "h3", hostname: "web" },
				]}
				total={3}
			/>,
		);
		expect(screen.getByRole("status")).toHaveTextContent(
			"2 of 3 hosts are offline: db, web. Their runs are queued and start when each host reconnects.",
		);
	});
});
