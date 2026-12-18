import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ConnectSso from "../../pages/ConnectSso";
import { oidcAPI } from "../../utils/api";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));
vi.mock("../../utils/api", () => ({
	oidcAPI: { pendingLink: vi.fn(), confirmLink: vi.fn() },
}));

const renderPage = (entry = "/login/connect-sso") =>
	render(
		<MemoryRouter initialEntries={[entry]}>
			<ConnectSso />
		</MemoryRouter>,
	);

const httpError = (status, error) =>
	Object.assign(new Error(String(status)), {
		response: { status, data: error ? { error } : {} },
	});

describe("ConnectSso", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...window.location, assign: vi.fn() },
		});
	});

	it("asks for the password and signs in after confirming", async () => {
		oidcAPI.pendingLink.mockResolvedValue({
			data: {
				username: "owner",
				email: "owner@corp.test",
				requiresPassword: true,
				requiresTfa: false,
			},
		});
		oidcAPI.confirmLink.mockResolvedValue({
			data: { redirect: "/?oidc=success" },
		});
		renderPage();
		expect(await screen.findByText("owner@corp.test")).toBeInTheDocument();
		expect(screen.getByText("owner")).toBeInTheDocument();
		expect(screen.getByText(/If this is not your account/)).toBeInTheDocument();
		expect(
			screen.getByText(
				/already uses the email.*To connect your SSO sign-in to it, confirm it is yours once with its PatchMon password\. After that, SSO signs you straight in\./,
			),
		).toBeInTheDocument();
		expect(screen.queryByLabelText("Authenticator code")).toBeNull();
		fireEvent.click(
			screen.getByRole("button", { name: "Connect and sign in" }),
		);
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Enter your PatchMon password",
		);
		expect(oidcAPI.confirmLink).not.toHaveBeenCalled();
		fireEvent.change(screen.getByLabelText("PatchMon password"), {
			target: { value: "secret" },
		});
		fireEvent.click(
			screen.getByRole("button", { name: "Connect and sign in" }),
		);
		await waitFor(() =>
			expect(window.location.assign).toHaveBeenCalledWith("/?oidc=success"),
		);
		expect(oidcAPI.confirmLink).toHaveBeenCalledWith("secret", "");
	});

	it("shows the server's refusal and lets the user retry", async () => {
		oidcAPI.pendingLink.mockResolvedValue({
			data: { email: "a@b.test", requiresPassword: true, requiresTfa: true },
		});
		oidcAPI.confirmLink.mockRejectedValue(httpError(401, "Incorrect password"));
		renderPage();
		fireEvent.change(await screen.findByLabelText("PatchMon password"), {
			target: { value: "wrong" },
		});
		fireEvent.change(screen.getByLabelText("Authenticator code"), {
			target: { value: "123456" },
		});
		fireEvent.click(
			screen.getByRole("button", { name: "Connect and sign in" }),
		);
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Incorrect password",
		);
		expect(
			screen.getByRole("button", { name: "Connect and sign in" }),
		).not.toBeDisabled();
	});

	it("explains a lockout", async () => {
		oidcAPI.pendingLink.mockResolvedValue({
			data: { email: "a@b.test", requiresPassword: true, requiresTfa: false },
		});
		oidcAPI.confirmLink.mockRejectedValue(httpError(429));
		renderPage();
		fireEvent.change(await screen.findByLabelText("PatchMon password"), {
			target: { value: "x" },
		});
		fireEvent.click(
			screen.getByRole("button", { name: "Connect and sign in" }),
		);
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Too many failed attempts",
		);
	});

	it("asks only for the code when the account has no password", async () => {
		oidcAPI.pendingLink.mockResolvedValue({
			data: { email: "a@b.test", requiresPassword: false, requiresTfa: true },
		});
		renderPage();
		expect(
			await screen.findByLabelText("Authenticator code"),
		).toBeInTheDocument();
		expect(screen.queryByLabelText("PatchMon password")).toBeNull();
	});

	it("sends an expired sign-in back to the sign-in page", async () => {
		oidcAPI.pendingLink.mockRejectedValue(httpError(410));
		renderPage();
		expect(await screen.findByText(/has expired/)).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: "Back to sign in" }),
		).toHaveAttribute("href", "/login");
	});

	it("moves to the expired view when the sign-in lapses while the form is open", async () => {
		oidcAPI.pendingLink.mockResolvedValue({
			data: { email: "a@b.test", requiresPassword: true, requiresTfa: false },
		});
		oidcAPI.confirmLink.mockRejectedValue(httpError(410));
		renderPage();
		fireEvent.change(await screen.findByLabelText("PatchMon password"), {
			target: { value: "x" },
		});
		fireEvent.click(
			screen.getByRole("button", { name: "Connect and sign in" }),
		);
		expect(await screen.findByText(/has expired/)).toBeInTheDocument();
	});

	it("names the client portal for a sign-in that came from it", async () => {
		oidcAPI.pendingLink.mockResolvedValue({
			data: {
				username: "owner",
				email: "owner@corp.test",
				requiresPassword: true,
				requiresTfa: false,
				method: "portal",
			},
		});
		renderPage();
		expect(
			await screen.findByRole("heading", {
				name: "Connect your client portal sign-in",
			}),
		).toBeInTheDocument();
		expect(
			screen.getByText(
				/To sign in to it through the client portal, confirm it is yours with its PatchMon password\. After that, the client portal signs you straight in while this email address matches your client portal account\./,
			),
		).toBeInTheDocument();
		expect(screen.queryByText(/SSO/)).toBeNull();
	});

	it.each([
		["/?portal=success", "/?portal=success"],
		["//evil.example", "/"],
		["https://evil.example", "/"],
	])(
		"follows the redirect %s only on this site",
		async (redirect, expected) => {
			oidcAPI.pendingLink.mockResolvedValue({
				data: { email: "a@b.test", requiresPassword: true, requiresTfa: false },
			});
			oidcAPI.confirmLink.mockResolvedValue({ data: { redirect } });
			renderPage();
			fireEvent.change(await screen.findByLabelText("PatchMon password"), {
				target: { value: "secret" },
			});
			fireEvent.click(
				screen.getByRole("button", { name: "Connect and sign in" }),
			);
			await waitFor(() =>
				expect(window.location.assign).toHaveBeenCalledWith(expected),
			);
		},
	);

	it("explains a lockout in client portal terms", async () => {
		oidcAPI.pendingLink.mockResolvedValue({
			data: {
				email: "a@b.test",
				requiresPassword: true,
				requiresTfa: false,
				method: "portal",
			},
		});
		oidcAPI.confirmLink.mockRejectedValue(httpError(429));
		renderPage();
		fireEvent.change(await screen.findByLabelText("PatchMon password"), {
			target: { value: "x" },
		});
		fireEvent.click(
			screen.getByRole("button", { name: "Connect and sign in" }),
		);
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Too many failed attempts. Wait a few minutes, then start again from the sign-in page.",
		);
	});

	it("sends an expired client portal sign-in back to the sign-in page", async () => {
		oidcAPI.pendingLink.mockRejectedValue(httpError(410));
		renderPage({ pathname: "/login/connect-sso", state: { via: "portal" } });
		expect(
			await screen.findByText(
				"This sign-in has expired. Start again from the sign-in page.",
			),
		).toBeInTheDocument();
	});
});
