import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import LinksModal from "../../components/LinksModal";
import Licences from "../../pages/Licences";
import { LICENCE_TEXTS } from "../../utils/licenceTexts";

vi.mock("../../components/CommunityLinks", () => ({
	ICON_MAP: {},
	useCommunityLinks: () => ({ links: [] }),
}));

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, isDark: false }),
}));

const wrap = (ui) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>{ui}</MemoryRouter>
		</QueryClientProvider>,
	);

const urlOf = (file) => LICENCE_TEXTS.find((t) => t.file === file)?.url;

describe("Licences and source code", () => {
	beforeEach(() => {
		vi.stubGlobal(
			"fetch",
			vi.fn(async (url) => ({ ok: true, text: async () => `text of ${url}` })),
		);
	});
	afterEach(() => vi.unstubAllGlobals());

	it("carries the licence of PatchMon and the third-party notices", () => {
		expect(urlOf("LICENSE")).toBeTruthy();
		expect(urlOf("THIRD-PARTY-NOTICES")).toBeTruthy();
	});

	it("shows each text and links to the public source", async () => {
		wrap(<Licences />);
		expect(
			await screen.findByText(`text of ${urlOf("LICENSE")}`),
		).toBeInTheDocument();
		await userEvent.click(
			screen.getByRole("radio", { name: "Third-party software" }),
		);
		expect(
			await screen.findByText(`text of ${urlOf("THIRD-PARTY-NOTICES")}`),
		).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: /Open as a text file/ }),
		).toHaveAttribute("href", urlOf("THIRD-PARTY-NOTICES"));
		expect(
			screen.getByRole("link", { name: /github\.com\/PatchMon\/PatchMon/ }),
		).toHaveAttribute("href", "https://github.com/PatchMon/PatchMon");
	});

	it("offers another try when a text does not load", async () => {
		fetch.mockResolvedValueOnce({ ok: false, status: 503 });
		wrap(<Licences />);
		await userEvent.click(
			await screen.findByRole("button", { name: "Try again" }),
		);
		expect(
			await screen.findByText(`text of ${urlOf("LICENSE")}`),
		).toBeInTheDocument();
	});

	it("is in the Links window, also when the other links are missing", async () => {
		const onClose = vi.fn();
		wrap(<LinksModal isOpen onClose={onClose} />);
		const link = screen.getByRole("link", { name: /Licences and source code/ });
		expect(link).toHaveAttribute("href", "/licences");
		await userEvent.click(link);
		expect(onClose).toHaveBeenCalled();
	});
});
