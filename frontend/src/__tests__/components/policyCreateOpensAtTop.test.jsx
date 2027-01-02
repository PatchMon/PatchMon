import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";

const create = vi.hoisted(() => vi.fn());

vi.mock("../../utils/policiesApi", async (orig) => {
	const real = await orig();
	return { ...real, policiesAPI: { ...real.policiesAPI, create } };
});

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }),
}));

import { NewPolicyModal } from "../../pages/Policies";

const Where = () => {
	const location = useLocation();
	return (
		<span data-testid="where">{`${location.pathname}${location.search}${location.hash}`}</span>
	);
};

describe("creating a policy", () => {
	it("opens the new policy at the top, not at Assignments", async () => {
		create.mockResolvedValue({ id: "p9", name: "Weekly" });
		const user = userEvent.setup();
		render(
			<QueryClientProvider client={new QueryClient()}>
				<MemoryRouter initialEntries={["/policies"]}>
					<Routes>
						<Route
							path="/policies"
							element={<NewPolicyModal isOpen onClose={() => {}} />}
						/>
						<Route path="/policies/:id" element={<Where />} />
					</Routes>
				</MemoryRouter>
			</QueryClientProvider>,
		);
		await user.type(screen.getByLabelText(/Name/), "Weekly");
		await user.keyboard("{Enter}");
		await waitFor(() =>
			expect(screen.getByTestId("where")).toHaveTextContent("/policies/p9"),
		);
		expect(screen.getByTestId("where").textContent).toBe("/policies/p9");
	});
});
