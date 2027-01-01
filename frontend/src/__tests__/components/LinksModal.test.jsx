import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { expect, it, vi } from "vitest";
import LinksModal from "../../components/LinksModal";
import { communityAPI } from "../../utils/api";

it("lists the client portal under Resources and opens it in a new tab", async () => {
	vi.spyOn(communityAPI, "getLinks").mockResolvedValue({
		links: [
			{ id: "discord", url: "https://patchmon.net/discord", label: "Discord" },
			{
				id: "portal",
				url: "https://portal.patchmon.net",
				label: "Client portal",
			},
		],
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<LinksModal isOpen onClose={() => {}} />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	const link = await screen.findByRole("link", { name: /Client portal/ });
	expect(link).toHaveAttribute("href", "https://portal.patchmon.net");
	expect(link).toHaveAttribute("target", "_blank");
	expect(screen.getByText("Resources").parentElement).toContainElement(link);
});
