import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import Login from "../../pages/Login";

vi.mock("../../components/CommunityLinks", () => ({
	LoginCommunityLinks: () => null,
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({}),
}));

afterEach(() => {
	vi.unstubAllGlobals();
	localStorage.removeItem("githubLatestRelease");
	localStorage.removeItem("githubReleaseCacheTime");
});

it.each([
	["2.1.3", "Update Available"],
	["", "Latest Release"],
])(
	"separates release notes from version status for installed version %j",
	async (version, status) => {
		vi.stubGlobal("fetch", async (url) => {
			const data = {
				"/api/v1/settings/login-settings": {
					show_github_version_on_login: true,
					current_version: version,
				},
				"/api/v1/auth/oidc/config": { enabled: false },
				"https://api.github.com/repos/PatchMon/PatchMon/releases/latest": {
					tag_name: "v2.1.8",
					name: "PatchMon v2.1.8",
					published_at: "2026-10-01T12:00:00Z",
					body: "Bug fixes",
				},
			};
			return { ok: !!data[url], json: async () => data[url] };
		});
		render(
			<MemoryRouter>
				<Login />
			</MemoryRouter>,
		);
		expect(await screen.findByText(status)).toBeInTheDocument();
		expect(screen.getByText("v2.1.8")).toBeInTheDocument();
		expect(screen.queryByText("PatchMon v2.1.8")).not.toBeInTheDocument();
		expect(
			screen.getByRole("heading", { name: "Release Notes" }),
		).toBeInTheDocument();
		expect(screen.getByText("Bug fixes")).toBeInTheDocument();
		if (version) {
			expect(screen.getByText("Installed version: 2.1.3")).toBeInTheDocument();
		} else {
			expect(screen.queryByText(/Installed version/)).not.toBeInTheDocument();
		}
	},
);
