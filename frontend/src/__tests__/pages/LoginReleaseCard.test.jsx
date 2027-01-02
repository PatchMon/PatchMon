import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Login from "../../pages/Login";

const mocks = vi.hoisted(() => ({ forcedDark: vi.fn() }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ login: vi.fn(), setAuthState: vi.fn() }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: true, isDark: false }),
	useForcedDark: mocks.forcedDark,
}));
vi.mock("../../components/glass/AmbientBackground", () => ({
	default: () => null,
}));
vi.mock("../../components/CommunityLinks", () => ({
	LoginCommunityLinks: () => null,
}));
vi.mock("../../components/glass/useMotionAllowed", () => ({
	useMotionAllowed: () => false,
}));
vi.mock("../../utils/routePrefetch", () => ({ prefetchRoute: vi.fn() }));
vi.mock("../../utils/api", () => ({
	authAPI: { verifyTfa: vi.fn(), signup: vi.fn() },
	getGlobalTimezone: vi.fn(() => "UTC"),
	isCorsError: vi.fn(() => false),
}));

const RELEASE = {
	tag_name: "v2.1.8",
	name: "Version 2.1.8",
	published_at: "2026-11-06T17:32:31Z",
	body: "A security hardening release with a switch in Settings.\n\n## Security\n\n**CVE-2026-109518 (apt)**: no more retries.",
};

const ok = (data) => Promise.resolve({ ok: true, json: () => data });

const renderLogin = () =>
	render(
		<MemoryRouter>
			<Login />
		</MemoryRouter>,
	);

describe("Login release card", () => {
	beforeEach(() => {
		localStorage.getItem.mockReset();
		localStorage.removeItem.mockReset();
		mocks.forcedDark.mockClear();
		vi.stubGlobal(
			"fetch",
			vi.fn((url) => {
				if (url.includes("login-settings"))
					return ok({
						show_github_version_on_login: true,
						current_version: "2.1.8",
					});
				if (url.includes("api.github.com")) return ok(RELEASE);
				return ok({});
			}),
		);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		localStorage.getItem.mockReset();
	});

	it("renders dark whatever the user's theme", () => {
		renderLogin();
		expect(mocks.forcedDark).toHaveBeenCalled();
	});

	it("shows a plain-text excerpt, a UK date and the version once", async () => {
		renderLogin();
		expect(
			await screen.findByText(
				"A security hardening release with a switch in Settings.",
			),
		).toBeInTheDocument();
		expect(screen.getByText(/Released 6 November 2026/)).toBeInTheDocument();
		expect(screen.getByText("v2.1.8")).toBeInTheDocument();
		expect(screen.queryByText("Version 2.1.8")).toBeNull();
		expect(document.body.textContent).not.toMatch(/##|\*\*/);
	});

	const loginSettings = (settings) =>
		fetch.mockImplementation((url) => {
			if (url.includes("login-settings")) return ok(settings);
			if (url.includes("api.github.com")) return ok(RELEASE);
			return ok({});
		});
	const labelled = (label) =>
		screen.getByText(label).parentElement.querySelector("dd").textContent;

	it("labels the installed and latest versions when an update is available", async () => {
		loginSettings({
			show_github_version_on_login: true,
			current_version: "2.1.3",
		});
		renderLogin();
		expect(await screen.findByText("Update Available")).toBeInTheDocument();
		expect(labelled("Installed version")).toBe("v2.1.3");
		expect(labelled("Latest version")).toBe("v2.1.8");
		expect(screen.getAllByText(/2\.1\.8/)).toHaveLength(1);
	});

	it("shows no installed version when the server does not send one", async () => {
		loginSettings({ show_github_version_on_login: true, current_version: "" });
		renderLogin();
		expect(await screen.findByText("Latest Release")).toBeInTheDocument();
		expect(screen.getByText("v2.1.8")).toBeInTheDocument();
		expect(screen.queryByText("Installed version")).toBeNull();
	});

	it("refetches a release cached with the old US date format", async () => {
		const stored = {
			githubLatestRelease: JSON.stringify({
				version: "v2.1.8",
				name: "Version 2.1.8",
				publishedAt: "November 6, 2026",
				body: "Old ## Security",
			}),
			githubReleaseCacheTime: String(Date.now()),
		};
		localStorage.getItem.mockImplementation((key) => stored[key] ?? null);
		renderLogin();
		expect(
			await screen.findByText(/Released 6 November 2026/),
		).toBeInTheDocument();
		expect(screen.queryByText(/November 6, 2026/)).toBeNull();
		expect(screen.queryByText(/Old/)).toBeNull();
		expect(localStorage.removeItem).toHaveBeenCalledWith("githubLatestRelease");
		expect(fetch).toHaveBeenCalledWith(
			expect.stringContaining("api.github.com"),
			expect.anything(),
		);
	});
});
