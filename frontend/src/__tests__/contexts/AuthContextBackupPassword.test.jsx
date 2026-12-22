import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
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
	const [result, setResult] = useState("pending");
	return (
		<>
			<span data-testid="flag">
				{String(user?.show_backup_password_reminder)}
			</span>
			<span data-testid="result">{result}</span>
			<button
				type="button"
				onClick={async () => {
					const { success } = await changePassword("", "New-Pass-9!");
					setResult(success ? "changed" : "refused");
				}}
			>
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
	[200, "changed", "false"],
	[403, "refused", "true"],
])(
	"change-password answering %i is %s and leaves the reminder flag %s",
	async (status, result, flag) => {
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
			expect(screen.getByTestId("result")).toHaveTextContent(result),
		);
		expect(screen.getByTestId("flag")).toHaveTextContent(flag);
	},
);
