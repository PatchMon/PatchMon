import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
	ThemeProvider,
	useForcedDark,
	useTheme,
} from "../../contexts/ThemeContext";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: null }),
}));
vi.mock("../../utils/api", () => ({
	userPreferencesAPI: { get: vi.fn(), update: vi.fn() },
}));

const seen = { isDark: null };
const Probe = () => {
	seen.isDark = useTheme().isDark;
	return null;
};
const DarkPage = () => {
	useForcedDark();
	return <Probe />;
};

const renderWith = (child) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<ThemeProvider>{child}</ThemeProvider>
		</QueryClientProvider>,
	);

describe("useForcedDark", () => {
	afterEach(() => {
		localStorage.getItem.mockReset();
		document.documentElement.classList.remove("dark");
	});

	it("keeps the page dark in light theme and restores light when it unmounts", () => {
		localStorage.getItem.mockReturnValue("light");
		const { rerender } = renderWith(<DarkPage />);
		expect(document.documentElement.classList.contains("dark")).toBe(true);
		expect(seen.isDark).toBe(true);
		expect(localStorage.setItem).not.toHaveBeenCalledWith("theme", "dark");

		rerender(
			<QueryClientProvider client={new QueryClient()}>
				<ThemeProvider>
					<Probe />
				</ThemeProvider>
			</QueryClientProvider>,
		);
		expect(document.documentElement.classList.contains("dark")).toBe(false);
		expect(seen.isDark).toBe(false);
	});
});
