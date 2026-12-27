import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";

const legal = vi.hoisted(() => ({ load: null, url: null }));
vi.mock("../msp/fleet/legalDocuments", () => ({
	ENTERPRISE_LICENCE: legal,
	PRIVACY_POLICY_URL: "https://example.com/privacy",
}));

import FleetDialog from "../msp/fleet/FleetDialog";
import ProvidedTerms from "../msp/fleet/ProvidedTerms";

const NAME = "PatchMon Enterprise Licence";
const onSubmit = vi.fn();
const outerClose = vi.fn();

const open = () =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<FleetDialog
				title="Join a fleet"
				icon={() => null}
				onClose={outerClose}
				onSubmit={onSubmit}
			>
				<ProvidedTerms name="Example MSP" />
			</FleetDialog>
		</QueryClientProvider>,
	);

beforeEach(() => {
	legal.load = null;
	legal.url = null;
	onSubmit.mockClear();
	outerClose.mockClear();
});

it("names the licence without a link while PatchMon does not carry the text", () => {
	open();
	expect(screen.getByText(/By joining you accept the/)).toHaveTextContent(
		`By joining you accept the ${NAME} for the PRO features. See also the Privacy Policy.`,
	);
	expect(screen.queryByRole("button", { name: NAME })).toBeNull();
	expect(screen.getAllByRole("link")).toHaveLength(1);
});

it("opens the text that PatchMon carries, over the join dialog", async () => {
	legal.load = () => Promise.resolve("1. Terms\n<b>not markup</b>");
	open();
	fireEvent.click(screen.getByRole("button", { name: NAME }));
	const box = await screen.findByRole("dialog", { name: NAME });
	expect(await screen.findByText(/1\. Terms/)).toHaveTextContent(
		"<b>not markup</b>",
	);
	expect(box.querySelector("a, b")).toBeNull();
	fireEvent.submit(box.querySelector("form"));
	expect(onSubmit).not.toHaveBeenCalled();
	fireEvent.keyDown(document, { key: "Escape" });
	await waitFor(() =>
		expect(screen.queryByRole("dialog", { name: NAME })).toBeNull(),
	);
	expect(outerClose).not.toHaveBeenCalled();
	expect(
		screen.getByRole("dialog", { name: "Join a fleet" }),
	).toBeInTheDocument();
});

it("shows the web address below the text when there is one", async () => {
	legal.load = () => Promise.resolve("Text");
	legal.url = "https://example.com/licence";
	open();
	fireEvent.click(screen.getByRole("button", { name: NAME }));
	expect(
		await screen.findByRole("link", { name: "https://example.com/licence" }),
	).toHaveAttribute("rel", "noopener noreferrer");
});

it("says so when the text cannot be loaded", async () => {
	legal.load = () => Promise.reject(new Error("gone"));
	open();
	fireEvent.click(screen.getByRole("button", { name: NAME }));
	expect(await screen.findByRole("alert")).toHaveTextContent(
		"The licence text could not be loaded.",
	);
});
