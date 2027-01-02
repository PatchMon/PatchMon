import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Licences from "../../pages/Licences";
import { versionAPI } from "../../utils/api";
import { LICENCE_TEXTS } from "../../utils/licenceTexts";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, isDark: false }),
}));
vi.mock("../../utils/api", () => ({ versionAPI: { getCurrent: vi.fn() } }));

const REPOSITORY = "https://github.com/PatchMon/PatchMon";
const urlOf = (file) => LICENCE_TEXTS.find((t) => t.file === file)?.url;
const answer = (text, type = "text/plain; charset=utf-8") => ({
	ok: true,
	headers: new Headers({ "content-type": type }),
	text: async () => text,
});

const show = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<Licences />
		</QueryClientProvider>,
	);

const sourceLink = () =>
	screen.getByRole("link", { name: /github\.com\/PatchMon\/PatchMon/ });

describe("Licences and source code", () => {
	beforeEach(() => {
		versionAPI.getCurrent.mockResolvedValue({ data: { version: "2.2.0" } });
		vi.stubGlobal(
			"fetch",
			vi.fn(async (url) => answer(`text of ${url}`)),
		);
	});
	afterEach(() => vi.unstubAllGlobals());

	it("names the running release and links to its source", async () => {
		show();
		expect(
			await screen.findByText(
				"The source code of PatchMon 2.2.0 is on GitHub, free of charge. PatchMon is open source under the AGPLv3, with Enterprise features under the PatchMon Enterprise Licence.",
			),
		).toBeInTheDocument();
		expect(sourceLink()).toHaveAttribute("href", `${REPOSITORY}/tree/v2.2.0`);
	});

	it.each([
		["a pre-release", { data: { version: "2.2.1-rc.61" } }],
		["an unknown version", { data: {} }],
		["no answer", null],
	])("links to the repository without a number for %s", async (_, res) => {
		if (res) versionAPI.getCurrent.mockResolvedValue(res);
		else versionAPI.getCurrent.mockRejectedValue(new Error("offline"));
		show();
		await screen.findByText(`text of ${urlOf("LICENSE")}`);
		expect(
			screen.getByText(/^The source code of PatchMon is on GitHub/),
		).toBeInTheDocument();
		expect(sourceLink()).toHaveAttribute("href", REPOSITORY);
	});

	it("says whom to ask for the source", () => {
		show();
		const mail = screen.getByRole("link", { name: "support@patchmon.net" });
		expect(mail).toHaveAttribute("href", "mailto:support@patchmon.net");
		expect(mail.closest("p")).toHaveTextContent(
			"Can't find the source of this version there? Write to support@patchmon.net and we'll send you a download link, free of charge.",
		);
	});

	it("shows each text", async () => {
		show();
		expect(
			screen.getByRole("radio", { name: "Core (AGPLv3)" }),
		).toHaveAttribute("aria-checked", "true");
		await screen.findByText(`text of ${urlOf("LICENSE")}`);
		await userEvent.click(
			screen.getByRole("radio", { name: "Third-party software" }),
		);
		await screen.findByText(`text of ${urlOf("THIRD-PARTY-NOTICES")}`);
		expect(
			screen.getByRole("link", { name: /Open as a text file/ }),
		).toHaveAttribute("href", urlOf("THIRD-PARTY-NOTICES"));
	});

	it.each([
		["an error", { ok: false, status: 503, headers: new Headers() }],
		["the app's own page", answer("<!doctype html>", "text/html")],
	])("asks for a reload when it gets %s", async (_, res) => {
		fetch.mockResolvedValueOnce(res);
		show();
		expect(await screen.findByText(/^Reload the page\./)).toBeInTheDocument();
		expect(screen.queryByText(/doctype/)).toBeNull();
		await userEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(
			await screen.findByText(`text of ${urlOf("LICENSE")}`),
		).toBeInTheDocument();
	});
});
