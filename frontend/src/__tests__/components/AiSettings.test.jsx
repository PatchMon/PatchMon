import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { aiAPI } = vi.hoisted(() => ({
	aiAPI: {
		getSettings: vi.fn(),
		getProviders: vi.fn(),
		updateSettings: vi.fn(),
		testConnection: vi.fn(),
	},
}));

vi.mock("../../utils/api", () => ({ aiAPI }));

import { ConfirmProvider } from "../../contexts/ConfirmContext";
import AiSettings from "../../pages/settings/AiSettings";

const PROVIDERS = [
	{
		id: "anthropic",
		name: "Anthropic",
		defaultModel: "claude",
		models: [{ id: "claude", name: "Claude" }],
	},
	{
		id: "openai",
		name: "OpenAI",
		defaultModel: "gpt",
		models: [{ id: "gpt", name: "GPT" }],
	},
];

const renderPage = async (settings) => {
	aiAPI.getSettings.mockResolvedValue({
		data: {
			ai_enabled: false,
			ai_provider: "anthropic",
			ai_model: "claude",
			ai_api_key_set: false,
			ai_api_key_invalid: false,
			...settings,
		},
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<ConfirmProvider>
					<AiSettings />
				</ConfirmProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	await screen.findByRole("option", { name: "OpenAI" });
	return userEvent.setup();
};

describe("AI settings", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		aiAPI.getProviders.mockResolvedValue({ data: { providers: PROVIDERS } });
		aiAPI.updateSettings.mockResolvedValue({ data: {} });
	});

	it("asks for a key before the assistant can be switched on", async () => {
		await renderPage();
		expect(
			screen.getByRole("switch", { name: "Enable AI Assistant" }),
		).toBeDisabled();
		expect(
			screen.getByText("Save an API key for Anthropic first."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Remove key" })).toBeNull();
	});

	it("lets an assistant that is on without a key be switched off", async () => {
		const user = await renderPage({ ai_enabled: true });
		await user.click(
			screen.getByRole("switch", { name: "Enable AI Assistant" }),
		);
		await waitFor(() =>
			expect(aiAPI.updateSettings).toHaveBeenCalledWith({ ai_enabled: false }),
		);
	});

	it("warns that the key goes before it changes the provider", async () => {
		const user = await renderPage({ ai_enabled: true, ai_api_key_set: true });
		await user.selectOptions(screen.getByLabelText("Provider"), "openai");
		expect(
			await screen.findByText(/The saved API key is removed/),
		).toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "Cancel" }));
		expect(aiAPI.updateSettings).not.toHaveBeenCalled();

		await user.selectOptions(screen.getByLabelText("Provider"), "openai");
		await user.click(
			await screen.findByRole("button", { name: "Change provider" }),
		);
		await waitFor(() =>
			expect(aiAPI.updateSettings).toHaveBeenCalledWith({
				ai_provider: "openai",
				ai_model: "gpt",
			}),
		);
	});

	it("saves a key together with the provider it was entered for", async () => {
		const user = await renderPage();
		await user.type(screen.getByLabelText("API Key"), " sk-1 ");
		await user.click(screen.getByRole("button", { name: "Save" }));
		await waitFor(() =>
			expect(aiAPI.updateSettings).toHaveBeenCalledWith({
				ai_provider: "anthropic",
				ai_model: "claude",
				ai_api_key: "sk-1",
			}),
		);
	});

	it("removes the stored key after a question", async () => {
		const user = await renderPage({ ai_enabled: true, ai_api_key_set: true });
		await user.click(screen.getByRole("button", { name: "Remove key" }));
		await user.click(await screen.findByRole("button", { name: "Cancel" }));
		expect(aiAPI.updateSettings).not.toHaveBeenCalled();
		await user.click(screen.getByRole("button", { name: "Remove key" }));
		const dialog = await screen.findByRole("dialog");
		await user.click(
			Array.from(dialog.querySelectorAll("button")).find(
				(b) => b.textContent === "Remove key",
			),
		);
		await waitFor(() =>
			expect(aiAPI.updateSettings).toHaveBeenCalledWith({ ai_api_key: "" }),
		);
	});
});
