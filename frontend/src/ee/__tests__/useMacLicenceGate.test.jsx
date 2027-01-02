import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	MAC_LICENCE_MESSAGE,
	macLicenceDestination,
	useMacLicenceGate,
} from "../macos/useMacLicenceGate";

const state = vi.hoisted(() => ({
	entitlements: undefined,
	tenant: undefined,
	perms: {},
	adminMode: false,
	navigate: null,
	info: null,
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: state.entitlements,
		tenant: state.tenant,
		canManageLicense: () => Boolean(state.perms.can_manage_license),
		hasPermission: (p) => Boolean(state.perms[p]),
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: state.adminMode } }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ info: state.info }),
}));
vi.mock("react-router-dom", async (importOriginal) => ({
	...(await importOriginal()),
	useNavigate: () => state.navigate,
}));

describe("macLicenceDestination", () => {
	it("sends licence managers to Licence settings when self-hosted", () => {
		expect(
			macLicenceDestination({
				cloud: false,
				canManageLicense: true,
				canManageBilling: true,
			}),
		).toBe("/settings/licence");
	});

	it("sends licence managers to Licence settings in Cloud too", () => {
		expect(macLicenceDestination({ canManageLicense: true })).toBe(
			"/settings/licence",
		);
	});

	it("has nowhere to send everyone else", () => {
		expect(macLicenceDestination({ canManageLicense: false })).toBeNull();
	});
});

describe("useMacLicenceGate", () => {
	beforeEach(() => {
		state.entitlements = { ui: { mac_agents: "unlicensed" } };
		state.perms = {};
		state.tenant = undefined;
		state.adminMode = false;
		state.navigate = vi.fn();
		state.info = vi.fn();
	});

	it("is unlocked when licensed or not loaded", () => {
		state.entitlements = { ui: { mac_agents: "licensed" } };
		expect(renderHook(() => useMacLicenceGate()).result.current.locked).toBe(
			false,
		);
		state.entitlements = undefined;
		expect(renderHook(() => useMacLicenceGate()).result.current.locked).toBe(
			false,
		);
	});

	it("navigates licence managers to Licence settings", () => {
		state.perms = { can_manage_license: true };
		const { result } = renderHook(() => useMacLicenceGate());
		expect(result.current.locked).toBe(true);
		let navigated;
		act(() => {
			navigated = result.current.redirect();
		});
		expect(navigated).toBe(true);
		expect(state.navigate).toHaveBeenCalledWith("/settings/licence");
		expect(state.info).not.toHaveBeenCalled();
	});

	it("navigates Cloud licence managers to Licence settings", () => {
		state.adminMode = true;
		state.perms = { can_manage_billing: true, can_manage_license: true };
		const { result } = renderHook(() => useMacLicenceGate());
		act(() => {
			result.current.redirect();
		});
		expect(state.navigate).toHaveBeenCalledWith("/settings/licence");
	});

	it("tells the administrator of a workspace to ask the provider", () => {
		state.tenant = { workspace: true };
		state.perms = { can_manage_license: true };
		const { result } = renderHook(() => useMacLicenceGate());
		act(() => {
			result.current.redirect();
		});
		expect(state.navigate).not.toHaveBeenCalled();
		expect(state.info).toHaveBeenCalledWith(
			"macOS agents need a licence. Ask your provider.",
		);
	});

	it("tells everyone else to ask an administrator", () => {
		const { result } = renderHook(() => useMacLicenceGate());
		let navigated;
		act(() => {
			navigated = result.current.redirect();
		});
		expect(navigated).toBe(false);
		expect(state.navigate).not.toHaveBeenCalled();
		expect(state.info).toHaveBeenCalledWith(MAC_LICENCE_MESSAGE);
	});
});
