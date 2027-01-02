import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ReleaseNotesModal from "../../components/ReleaseNotesModal";

const acceptReleaseNotes = vi.fn();
const state = { glass: true, motion: false, adminMode: true };

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		acceptReleaseNotes,
		user: { newsletter_subscribed: true },
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: state.adminMode } }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useThemeOptional: () => ({ isGlass: state.glass }),
}));
vi.mock("../../components/glass/useMotionAllowed", () => ({
	useMotionAllowed: () => state.motion,
}));
vi.mock("../../utils/api", () => ({
	authAPI: { subscribeNewsletter: vi.fn() },
	versionAPI: {
		getCurrent: () => Promise.resolve({ data: { version: "1.2.3" } }),
	},
}));

const setup = async (onAccept = vi.fn()) => {
	const view = render(
		<QueryClientProvider client={new QueryClient()}>
			<button type="button">Opener</button>
			<ReleaseNotesModal isOpen onAccept={onAccept} />
		</QueryClientProvider>,
	);
	await screen.findByText("v1.2.3");
	return { onAccept, ...view };
};

describe("ReleaseNotesModal", () => {
	beforeEach(() => {
		state.glass = true;
		state.motion = false;
		state.adminMode = true;
		document.body.style.overflow = "";
		acceptReleaseNotes.mockReset();
		acceptReleaseNotes.mockResolvedValue({ success: true });
		vi.stubGlobal(
			"fetch",
			vi.fn(() => Promise.resolve({ json: () => ({}) })),
		);
	});

	it.each([true, false])("is a labelled modal dialog (glass=%s)", async (g) => {
		state.glass = g;
		await setup();
		const dialog = screen.getByRole("dialog");
		expect(dialog).toHaveAttribute("aria-modal", "true");
		expect(screen.getByText("What's New")).toHaveAttribute(
			"id",
			dialog.getAttribute("aria-labelledby"),
		);
		expect(dialog.contains(document.activeElement)).toBe(true);
	});

	it("accepts once on backdrop click", async () => {
		const { onAccept } = await setup();
		fireEvent.click(screen.getByLabelText("Close modal"));
		await vi.waitFor(() => expect(onAccept).toHaveBeenCalledTimes(1));
		expect(acceptReleaseNotes).toHaveBeenCalledTimes(1);
		expect(acceptReleaseNotes).toHaveBeenCalledWith("1.2.3");
	});

	it("accepts once on double Escape and Escape then backdrop click", async () => {
		const { onAccept } = await setup();
		fireEvent.keyDown(document, { key: "Escape" });
		fireEvent.keyDown(document, { key: "Escape" });
		fireEvent.click(screen.getByLabelText("Close modal"));
		await vi.waitFor(() => expect(onAccept).toHaveBeenCalledTimes(1));
		expect(acceptReleaseNotes).toHaveBeenCalledTimes(1);
	});

	it("locks body scroll and restores it on unmount", async () => {
		const { unmount } = await setup();
		expect(document.body.style.overflow).toBe("hidden");
		unmount();
		expect(document.body.style.overflow).toBe("");
	});

	it("returns focus to the opener on close", async () => {
		const opener = () => screen.getByText("Opener");
		const view = await setup();
		opener().focus();
		view.rerender(
			<QueryClientProvider client={new QueryClient()}>
				<button type="button">Opener</button>
				<ReleaseNotesModal isOpen={false} onAccept={view.onAccept} />
			</QueryClientProvider>,
		);
		expect(document.activeElement).toBe(opener());
	});

	it("wraps Tab inside the dialog", async () => {
		await setup();
		const dialog = screen.getByRole("dialog");
		const buttons = dialog.querySelectorAll("button, a[href]");
		const first = buttons[0];
		const last = buttons[buttons.length - 1];
		last.focus();
		fireEvent.keyDown(document.activeElement, { key: "Tab" });
		expect(document.activeElement).toBe(first);
		fireEvent.keyDown(first, { key: "Tab", shiftKey: true });
		expect(document.activeElement).toBe(last);
	});

	it("enters via translate and scale when motion is allowed", async () => {
		state.motion = true;
		const frames = [];
		vi.stubGlobal("requestAnimationFrame", (cb) => {
			frames.push(cb);
			return frames.length;
		});
		vi.stubGlobal("cancelAnimationFrame", () => {});
		try {
			await setup();
			const dialog = screen.getByRole("dialog");
			expect(dialog.style.scale).toBe("0.96");
			await act(async () => {
				while (frames.length) frames.shift()(0);
			});
			expect(dialog.style.scale).toBe("1");
			expect(screen.getByLabelText("Close modal").className).toContain(
				"bg-secondary-900/40",
			);
		} finally {
			vi.unstubAllGlobals();
		}
	});

	it("decides Cloud from admin_mode, not the hostname", async () => {
		const cloud = await setup();
		expect(screen.queryByText(/Join Membership/)).toBeNull();
		expect(screen.queryByText(/Buy me a Coffee/)).toBeNull();
		cloud.unmount();
		state.adminMode = false;
		await setup();
		for (let i = 0; i < 5 && !screen.queryByText(/Buy me a Coffee/); i++) {
			const next = screen.queryAllByRole("button", { name: /Next/ })[0];
			if (!next) break;
			await act(async () => fireEvent.click(next));
		}
		expect(screen.getByText(/Buy me a Coffee/)).toBeInTheDocument();
		expect(screen.queryByText(/Join Membership/)).toBeNull();
	});
});
