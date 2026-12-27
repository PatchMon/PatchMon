import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { expect, it, vi } from "vitest";
import api from "../../utils/api";
import { FindingsList } from "../vulnerabilities/ExposureTab";

vi.mock("../../utils/api", () => ({ default: { get: vi.fn() } }));

const finding = {
	host_id: "h1",
	hostname: "web-01",
	kind: "website",
	ref: "/etc/site.pem",
	severity: "high",
	title: "Certificate expires",
	data: { server_names: ["a.example"], server_names_total: 3 },
};

const show = (props, data = finding.data) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<FindingsList rows={[{ ...finding, data }]} {...props} />
			</MemoryRouter>
		</QueryClientProvider>,
	);

it("shows the first names and loads the others in pages", async () => {
	api.get
		.mockResolvedValueOnce({
			data: {
				items: ["a.example", "b.example"],
				page: 1,
				page_size: 2,
				total: 3,
			},
		})
		.mockResolvedValueOnce({
			data: { items: ["c.example"], page: 2, page_size: 2, total: 3 },
		});
	show();
	expect(screen.getAllByText(/a\.example and 2 more/)[0]).toBeInTheDocument();
	fireEvent.click(
		screen.getAllByRole("button", { name: "Show all 3 names" })[0],
	);
	fireEvent.click(
		(await screen.findAllByRole("button", { name: "Show more names" }))[0],
	);
	expect(
		(await screen.findAllByText("a.example, b.example, c.example"))[0],
	).toBeInTheDocument();
	expect(api.get.mock.calls.map((c) => c[1].params)).toEqual([
		{ host_id: "h1", ref: "/etc/site.pem", page: 1 },
		{ host_id: "h1", ref: "/etc/site.pem", page: 2 },
	]);
});

it("has no button where the names cannot be loaded", () => {
	show({ allNames: false });
	expect(screen.getAllByText(/and 2 more/)[0]).toBeInTheDocument();
	expect(screen.queryByRole("button")).not.toBeInTheDocument();
});

it("has no button when all names are shown", () => {
	show({}, { server_names: ["a.example"], server_names_total: 1 });
	expect(screen.getAllByText("a.example")[0]).toBeInTheDocument();
	expect(screen.queryByRole("button")).not.toBeInTheDocument();
});
