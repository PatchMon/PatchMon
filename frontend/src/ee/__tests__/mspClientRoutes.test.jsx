import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { expect, it, vi } from "vitest";
import ClientRoutes from "../msp/client/ClientRoutes";
import { mspMeQuery } from "../msp/mspApi";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1" },
		isLoading: false,
		isAuthenticated: () => true,
		hasPermission: () => true,
		canViewDashboard: () => true,
		canViewHosts: () => true,
		canViewPackages: () => true,
		hasModule: () => false,
	}),
}));
vi.mock("../../components/Layout", () => ({
	default: ({ children }) => children,
}));
vi.mock("../../pages/Dashboard", () => ({ default: () => "dashboard" }));
vi.mock("../msp/client/ClientVulnerabilities", () => ({
	default: () => "vulnerabilities page",
}));

it("opens Vulnerabilities while the auth context still lags behind msp/me", async () => {
	const client = new QueryClient();
	client.setQueryData(mspMeQuery("u1").queryKey, {
		client_name: "Coastline Cars",
		modules: { pmvas: true },
	});
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={["/vulnerabilities"]}>
				<ClientRoutes />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	expect(await screen.findByText("vulnerabilities page")).toBeInTheDocument();
});
