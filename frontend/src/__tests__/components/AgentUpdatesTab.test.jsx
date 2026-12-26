import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../utils/api", () => ({
	settingsAPI: { get: vi.fn(), update: vi.fn(), getServerUrl: vi.fn() },
}));

import AgentUpdatesTab from "../../components/settings/AgentUpdatesTab";
import { settingsAPI } from "../../utils/api";
import { windowsRemoveCommand } from "../../utils/windowsScript";

const SERVER = "https://patchmon.example.invalid";
const INTERVAL = "Agent Update Interval (minutes)";
const MAX_AGE = "Maximum cache age (minutes)";

const show = async (settings = {}) => {
	settingsAPI.get.mockResolvedValue({
		data: { update_interval: 60, apt_disable_retries: true, ...settings },
	});
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<AgentUpdatesTab />
		</QueryClientProvider>,
	);
	return screen.findByLabelText(INTERVAL);
};
const type = (box, value) => fireEvent.change(box, { target: { value } });
const save = () => screen.getByRole("button", { name: /Save and deploy/ });

beforeEach(() => {
	vi.clearAllMocks();
	settingsAPI.update.mockResolvedValue({ data: {} });
	settingsAPI.getServerUrl.mockResolvedValue({ data: { server_url: SERVER } });
});

describe("the interval box", () => {
	it("keeps what is typed, digit by digit, and saves it", async () => {
		const box = await show();
		expect(save()).toBeDisabled();
		for (const text of ["", "1", "12", "120"]) {
			type(box, text);
			expect(box.value).toBe(text);
		}
		expect(screen.getByText("2 hours")).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Set 120 minutes" }),
		).toHaveAttribute("aria-pressed", "true");
		expect(save()).toBeEnabled();
		fireEvent.blur(box);
		expect(box).toHaveValue(120);
		fireEvent.click(save());
		await waitFor(() =>
			expect(settingsAPI.update).toHaveBeenCalledWith(
				expect.objectContaining({ updateInterval: 120 }),
			),
		);
	});

	it.each([
		["33", 35],
		["100", 120],
		["3", 5],
		["9999", 1440],
	])(
		"turns %s into the nearest allowed interval, %i, on leaving",
		async (typed, kept) => {
			const box = await show();
			type(box, typed);
			fireEvent.blur(box);
			expect(box).toHaveValue(kept);
		},
	);

	it("takes the value on Enter, and sends nothing", async () => {
		const box = await show();
		type(box, "30");
		fireEvent.keyDown(box, { key: "Enter" });
		expect(
			screen.getByRole("button", { name: "Set 30 minutes" }),
		).toHaveAttribute("aria-pressed", "true");
		expect(fireEvent.submit(box.form)).toBe(false);
		expect(settingsAPI.update).not.toHaveBeenCalled();
	});

	it("goes back to the last value when it is left empty", async () => {
		const box = await show({ update_interval: 180 });
		await waitFor(() => expect(box).toHaveValue(180));
		type(box, "");
		fireEvent.blur(box);
		expect(box).toHaveValue(180);
	});

	it("shows a stored interval as it is until somebody changes it", async () => {
		const box = await show({ update_interval: 90 });
		await waitFor(() => expect(box).toHaveValue(90));
		expect(screen.getByText("1 hour 30 min")).toBeInTheDocument();
		fireEvent.blur(box);
		expect(box).toHaveValue(90);
		expect(save()).toBeDisabled();
	});

	it("follows a preset and the slider", async () => {
		const box = await show();
		fireEvent.click(screen.getByRole("button", { name: "Set 45 minutes" }));
		expect(box).toHaveValue(45);
		type(screen.getByRole("slider", { name: "Update interval slider" }), "700");
		expect(box).toHaveValue(720);
	});
});

it("names the cache age box and keeps what is typed there too", async () => {
	await show({
		package_cache_refresh_mode: "if_stale",
		package_cache_refresh_max_age: 60,
	});
	const box = await screen.findByLabelText(MAX_AGE);
	type(box, "");
	expect(box.value).toBe("");
	type(box, "90");
	fireEvent.blur(box);
	fireEvent.click(save());
	await waitFor(() =>
		expect(settingsAPI.update).toHaveBeenCalledWith(
			expect.objectContaining({
				packageCacheRefreshMaxAge: 90,
				updateInterval: 60,
			}),
		),
	);
});

it("switches apt retries and automatic updates", async () => {
	await show();
	const retries = screen.getByRole("switch", {
		name: "Disable apt download retries",
	});
	const updates = screen.getByRole("switch", {
		name: "Enable Automatic Agent Updates",
	});
	await waitFor(() => expect(retries).toBeChecked());
	fireEvent.click(retries);
	fireEvent.click(updates);
	fireEvent.click(save());
	await waitFor(() =>
		expect(settingsAPI.update).toHaveBeenCalledWith(
			expect.objectContaining({ aptDisableRetries: false, autoUpdate: true }),
		),
	);
});

describe("the uninstall commands", () => {
	const copied = vi.fn();
	const copy = async (name, command) => {
		fireEvent.click(screen.getByRole("button", { name }));
		await waitFor(() => expect(copied).toHaveBeenLastCalledWith(command));
	};

	beforeEach(() => {
		copied.mockResolvedValue(undefined);
		Object.defineProperty(navigator, "clipboard", {
			configurable: true,
			value: { writeText: copied },
		});
	});

	it.each([
		[false, "-s"],
		[true, "-sk"],
	])("copies what it shows, self-signed %s", async (selfSigned, flags) => {
		await show({ ignore_ssl_self_signed: selfSigned });
		const card = within(
			screen.getByRole("region", { name: "Agent Uninstall Command" }),
		);
		const base = `curl ${flags} ${SERVER}/api/v1/hosts/remove | sudo`;
		expect(await card.findByText(`${base} sh`)).toBeInTheDocument();
		await copy("Copy standard removal command", `${base} sh`);
		expect(card.getByText(`${base} REMOVE_BACKUPS=1 sh`)).toBeInTheDocument();
		await copy("Copy complete removal command", `${base} REMOVE_BACKUPS=1 sh`);
		expect(
			await screen.findByText("Complete removal command copied!"),
		).toBeInTheDocument();
	});

	it("has the Windows commands too", async () => {
		await show();
		await waitFor(() => expect(document.body.textContent).toContain(SERVER));
		fireEvent.click(screen.getByRole("button", { name: "Windows" }));
		expect(
			screen.getByText("Run PowerShell as Administrator."),
		).toBeInTheDocument();
		await copy("Copy standard removal command", windowsRemoveCommand(SERVER));
		await copy(
			"Copy complete removal command",
			windowsRemoveCommand(SERVER, " -RemoveAll -Force"),
		);
	});
});
