import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthProvider, useAuth } from "../../contexts/AuthContext";

vi.mock("../../queries/pageQueries", () => ({
	licenseEntitlementsQuery: {
		queryKey: ["license", "entitlements"],
		queryFn: () => Promise.resolve({ state: "unlicensed", modules: {} }),
	},
}));

const json = (status, body) =>
	Promise.resolve({
		ok: status < 400,
		status,
		json: () => Promise.resolve(body),
	});

const Probe = () => {
	const { user, changePassword } = useAuth();
	return (
		<>
			<span data-testid="flag">
				{String(user?.show_backup_password_reminder)}
			</span>
			<button type="button" onClick={() => changePassword("", "New-Pass-9!")}>
				Set
			</button>
		</>
	);
};

afterEach(() => {
	localStorage.clear();
	vi.unstubAllGlobals();
});

it.each([
	[200, "false"],
	[403, "true"],
])(
	"change-password answering %i leaves the reminder flag %s",
	async (status, flag) => {
		const fetchMock = vi.fn((url) => {
			if (url === "/api/v1/auth/profile") {
				return json(200, {
					user: { id: "u1", show_backup_password_reminder: true },
				});
			}
			if (url === "/api/v1/auth/change-password") return json(status, {});
			return json(200, {});
		});
		vi.stubGlobal("fetch", fetchMock);
		render(
			<QueryClientProvider client={new QueryClient()}>
				<AuthProvider>
					<Probe />
				</AuthProvider>
			</QueryClientProvider>,
		);
		await waitFor(() =>
			expect(screen.getByTestId("flag")).toHaveTextContent("true"),
		);
		fireEvent.click(screen.getByRole("button", { name: "Set" }));
		await waitFor(() =>
			expect(fetchMock.mock.calls.map(([url]) => url)).toContain(
				"/api/v1/auth/change-password",
			),
		);
		await waitFor(() =>
			expect(screen.getByTestId("flag")).toHaveTextContent(flag),
		);
	},
);
