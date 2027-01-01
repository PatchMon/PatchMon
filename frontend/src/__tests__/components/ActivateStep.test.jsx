import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ActivateStep, {
	takeSignupFromWizard,
	WIZARD_SIGNUP_KEY,
} from "../../components/wizard/ActivateStep";
import { licenseAPI } from "../../utils/api";
import { SIGNUP_STATE_KEY } from "../../utils/licenceSignup";

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({
		settings: { client_portal_url: "https://portal.example.invalid" },
	}),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	licenseAPI: { getStatus: vi.fn(), getEntitlements: vi.fn() },
}));

const STATUS = {
	state: "unlicensed",
	managed: false,
	install: { install_id: "inst-1" },
	seats: { active_hosts_30d: 0, macos_agents: 0 },
};

const setLicence = (status = STATUS, entitlements = { cloud: false }) => {
	licenseAPI.getStatus.mockResolvedValue({ data: status });
	licenseAPI.getEntitlements.mockResolvedValue({ data: entitlements });
};

describe("ActivateStep", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		sessionStorage.clear();
		setLicence();
	});

	it("offers the three choices on a self-hosted install", async () => {
		const onFinish = vi.fn();
		render(<ActivateStep adminMode={false} onFinish={onFinish} />);
		expect(
			await screen.findByRole("heading", { name: "Choose a plan" }),
		).toBeInTheDocument();
		expect(screen.getAllByText("Community Registered").length).toBeGreaterThan(
			0,
		);
		expect(screen.getAllByText("PRO").length).toBeGreaterThan(0);
		expect(screen.getAllByText("Community (you)").length).toBeGreaterThan(0);
		expect(
			screen.getAllByText("Unlocked on 25 hosts, 1 scan a day").length,
		).toBeGreaterThan(0);
		expect(screen.queryByText(/25 Macs/)).toBeNull();
		expect(
			screen.getByText(/manage your licence at any time in Settings › Licence/),
		).toBeInTheDocument();
		expect(screen.queryByText(/£|\$|€/)).toBeNull();
		expect(onFinish).not.toHaveBeenCalled();
	});

	it.each([
		["Cloud", STATUS, { cloud: true }, false],
		["managed", { ...STATUS, managed: true }, { cloud: false }, false],
		["admin mode", STATUS, { cloud: false }, true],
		...["active", "grace", "read_only", "invalid"].map((state) => [
			`a licence that is ${state}`,
			{ ...STATUS, state },
			{ cloud: false },
			false,
		]),
	])(
		"finishes straight away on %s",
		async (_name, status, entitlements, adminMode) => {
			setLicence(status, entitlements);
			const onFinish = vi.fn();
			render(<ActivateStep adminMode={adminMode} onFinish={onFinish} />);
			await waitFor(() => expect(onFinish).toHaveBeenCalledWith());
			expect(
				screen.queryByRole("heading", { name: "Choose a plan" }),
			).toBeNull();
		},
	);

	it("reads the licence once even when onFinish changes between renders", async () => {
		const { rerender } = render(
			<ActivateStep adminMode={false} onFinish={vi.fn()} />,
		);
		rerender(<ActivateStep adminMode={false} onFinish={vi.fn()} />);
		rerender(<ActivateStep adminMode={false} onFinish={vi.fn()} />);
		await screen.findByRole("heading", { name: "Choose a plan" });
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(1);
		expect(licenseAPI.getEntitlements).toHaveBeenCalledTimes(1);
	});

	it("finishes through the latest onFinish", async () => {
		setLicence(STATUS, { cloud: true });
		const first = vi.fn();
		const latest = vi.fn();
		const { rerender } = render(
			<ActivateStep adminMode={false} onFinish={first} />,
		);
		rerender(<ActivateStep adminMode={false} onFinish={latest} />);
		await waitFor(() => expect(latest).toHaveBeenCalledWith());
		expect(first).not.toHaveBeenCalled();
	});

	it("never blocks setup when the licence cannot be read", async () => {
		licenseAPI.getStatus.mockRejectedValue(new Error("down"));
		const onFinish = vi.fn();
		render(<ActivateStep adminMode={false} onFinish={onFinish} />);
		await waitFor(() => expect(onFinish).toHaveBeenCalledWith());
	});

	it("completes setup on Skip and on Continue as Community", async () => {
		const onFinish = vi.fn();
		render(<ActivateStep adminMode={false} onFinish={onFinish} />);
		fireEvent.click(await screen.findByRole("button", { name: "Skip" }));
		fireEvent.click(
			screen.getAllByRole("button", { name: "Continue as Community" })[0],
		);
		expect(onFinish).toHaveBeenCalledTimes(2);
		expect(onFinish).toHaveBeenNthCalledWith(1);
		expect(sessionStorage.getItem(WIZARD_SIGNUP_KEY)).toBeNull();
	});

	it.each([["Register free"], ["See prices"]])(
		"%s starts the portal signup and marks it as from the wizard",
		async (button) => {
			const assign = vi.fn();
			const original = window.location;
			Object.defineProperty(window, "location", {
				configurable: true,
				value: { ...original, origin: "https://pm.example.invalid", assign },
			});
			try {
				const onFinish = vi.fn();
				render(<ActivateStep adminMode={false} onFinish={onFinish} />);
				fireEvent.click(
					(await screen.findAllByRole("button", { name: button }))[0],
				);
				await waitFor(() => expect(assign).toHaveBeenCalled());
				const url = new URL(assign.mock.calls[0][0]);
				expect(onFinish).toHaveBeenCalledWith({ leaving: true });
				expect(url.origin + url.pathname).toBe(
					"https://portal.example.invalid/customer-signup",
				);
				expect(url.searchParams.get("install")).toBe("inst-1");
				expect(url.searchParams.get("hosts")).toBe("0");
				expect(url.searchParams.get("macs")).toBe("0");
				expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBe(
					url.searchParams.get("state"),
				);
				expect(takeSignupFromWizard()).toBe(true);
				expect(takeSignupFromWizard()).toBe(false);
			} finally {
				Object.defineProperty(window, "location", {
					configurable: true,
					value: original,
				});
			}
		},
	);
});
