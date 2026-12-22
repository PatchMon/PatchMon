import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const settings = vi.hoisted(() => ({
	value: {
		admin_mode: true,
		client_portal_url: "https://portal.example.invalid",
	},
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	licenseAPI: {
		getEntitlements: vi.fn(() =>
			Promise.resolve({
				data: { state: "active", cloud: true, plan: "cloud_free" },
			}),
		),
		getStatus: vi.fn(() => Promise.resolve({ data: {} })),
		getSupport: vi.fn(() => Promise.resolve({ data: {} })),
	},
	communityAPI: { getLinks: vi.fn(() => Promise.reject(new Error("offline"))) },
	accountLinkAPI: { getStatus: vi.fn() },
	supportTicketsAPI: {
		getCover: vi.fn(() => Promise.resolve({ data: { unknown: true } })),
		list: vi.fn(),
		get: vi.fn(),
		reply: vi.fn(),
	},
}));

import { AuthProvider, useAuth } from "../../contexts/AuthContext";
import SettingsSupport from "../../pages/settings/SettingsSupport";
import { accountLinkAPI, supportTicketsAPI } from "../../utils/api";
import { clearTicketDrafts } from "../../utils/ticketDrafts";

const linkedAs = (as) => ({
	data: {
		available: true,
		server: { status: "active" },
		me: {
			status: as ? "linked" : "none",
			browser: "known",
			as,
			scopes: as ? ["plan", "tickets"] : [],
			can_connect: false,
		},
	},
});
const unavailable = Object.assign(new Error("503"), {
	response: { status: 503, data: { code: "temporarily_unavailable" } },
});
const ticketOf = (text) => ({
	data: {
		ticket: {
			reference: "T-2652-0007",
			subject: text,
			status: "open",
			can_reply: true,
		},
		messages: [{ id: "1", from: "you", text, attachments: [] }],
	},
});

let user;
let profileStatus;
const Page = () => (useAuth().user ? <SettingsSupport /> : null);

beforeEach(async () => {
	vi.clearAllMocks();
	clearTicketDrafts();
	user = { id: "u1", username: "ana" };
	profileStatus = 200;
	global.fetch = vi.fn((url) => {
		const profile = url === "/api/v1/auth/profile";
		const status = profile ? profileStatus : 200;
		return Promise.resolve({
			ok: status < 400,
			status,
			json: () =>
				Promise.resolve(profile ? { user } : { can_use_support: true }),
		});
	});
	accountLinkAPI.getStatus.mockResolvedValue(linkedAs("ana@example.com"));
	supportTicketsAPI.get.mockResolvedValue(ticketOf("Ana private"));
	supportTicketsAPI.list.mockResolvedValue({ data: { tickets: [] } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter initialEntries={["/settings/support?ticket=T-2652-0007"]}>
				<AuthProvider>
					<Page />
				</AuthProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	fireEvent.change(await screen.findByRole("textbox", { name: "Reply" }), {
		target: { value: "Ana unsent" },
	});
});
afterEach(() => clearTicketDrafts());

const benSignsInElsewhere = () => {
	user = { id: "u2", username: "ben" };
	act(() => {
		window.dispatchEvent(
			new StorageEvent("storage", {
				key: "user",
				oldValue: JSON.stringify({ id: "u1" }),
				newValue: JSON.stringify({ id: "u2" }),
			}),
		);
	});
};
const expectNothingOfAna = () => {
	expect(document.body.textContent).not.toMatch(/Ana private/);
	expect(screen.queryByDisplayValue("Ana unsent")).toBeNull();
};

it.each([
	["has no link", () => Promise.resolve(linkedAs(null))],
	["has a status that answers 503", () => Promise.reject(unavailable)],
	["has a status that is still loading", () => new Promise(() => {})],
	["is linked", () => Promise.resolve(linkedAs("ben@example.com"))],
	[
		"is linked to the same account",
		() => Promise.resolve(linkedAs("ana@example.com")),
	],
])("leaves nothing of one user when the next one %s", async (_name, answer) => {
	accountLinkAPI.getStatus.mockImplementation(answer);
	supportTicketsAPI.get.mockReturnValue(new Promise(() => {}));
	benSignsInElsewhere();
	expectNothingOfAna();
	await act(() => new Promise((r) => setTimeout(r, 50)));
	expectNothingOfAna();
	const send = screen.queryByRole("button", { name: "Send reply" });
	if (send) fireEvent.click(send);
	expect(supportTicketsAPI.reply).not.toHaveBeenCalled();
});

it("leaves nothing either when the new user cannot be read", async () => {
	profileStatus = 503;
	accountLinkAPI.getStatus.mockRejectedValue(unavailable);
	supportTicketsAPI.get.mockReturnValue(new Promise(() => {}));
	benSignsInElsewhere();
	await act(() => new Promise((r) => setTimeout(r, 50)));
	expectNothingOfAna();
});

it("sends for the person who wrote it", async () => {
	supportTicketsAPI.reply.mockResolvedValue({ data: { message: { id: "2" } } });
	fireEvent.click(screen.getByRole("button", { name: "Send reply" }));
	await waitFor(() => expect(supportTicketsAPI.reply).toHaveBeenCalledTimes(1));
});

describe("the back button", () => {
	const leave = () => window.dispatchEvent(new Event("pagehide"));
	const comeBackAs = (id) => {
		localStorage.getItem.mockReturnValue(JSON.stringify({ id }));
		act(() => {
			window.dispatchEvent(
				Object.assign(new Event("pageshow"), { persisted: true }),
			);
		});
	};
	afterEach(() => localStorage.getItem.mockReset());

	it("finds the text again for the same user", async () => {
		leave();
		expectNothingOfAna();
		comeBackAs("u1");
		expect(await screen.findByDisplayValue("Ana unsent")).toBeInTheDocument();
	});

	it("shows nothing of the last user to the next one", async () => {
		leave();
		expectNothingOfAna();
		user = { id: "u2", username: "ben" };
		accountLinkAPI.getStatus.mockResolvedValue(linkedAs("ben@example.com"));
		supportTicketsAPI.get.mockReturnValue(new Promise(() => {}));
		comeBackAs("u2");
		expectNothingOfAna();
		await act(() => new Promise((r) => setTimeout(r, 50)));
		expectNothingOfAna();
	});
});
