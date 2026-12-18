import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
	createContext,
	useContext,
	useEffect,
	useLayoutEffect,
	useState,
} from "react";
import { userPreferencesAPI } from "../utils/api";
import {
	clearShellVars,
	normaliseUiStyle,
	UI_STYLES,
} from "../utils/glassStyle";
import { useAuth } from "./AuthContext";

const ThemeContext = createContext();

export const useTheme = () => {
	const context = useContext(ThemeContext);
	if (!context) {
		throw new Error("useTheme must be used within a ThemeProvider");
	}
	return context;
};

const readStorage = (key) => {
	try {
		return localStorage.getItem(key);
	} catch {
		return null;
	}
};

const writeStorage = (key, value) => {
	try {
		localStorage.setItem(key, value);
	} catch {}
};

export const useThemeOptional = () => useContext(ThemeContext);

export const useForcedDark = () => {
	const { setForcedDark } = useTheme();
	useLayoutEffect(() => {
		document.documentElement.classList.add("dark");
		setForcedDark(true);
		return () => setForcedDark(false);
	}, [setForcedDark]);
};

export const ThemeProvider = ({ children }) => {
	const queryClient = useQueryClient();
	const [theme, setTheme] = useState(() => {
		// Check localStorage first for immediate render
		const savedTheme = localStorage.getItem("theme");
		if (savedTheme) {
			return savedTheme;
		}
		// Check system preference
		if (window.matchMedia("(prefers-color-scheme: dark)").matches) {
			return "dark";
		}
		return "light";
	});
	const [uiStyle, setUiStyleState] = useState(() =>
		normaliseUiStyle(readStorage("uiStyle")),
	);
	const [reduceMotion, setReduceMotionState] = useState(
		() => readStorage("reduceMotion") === "true",
	);
	const [forcedDark, setForcedDark] = useState(false);
	const isDark = theme === "dark" || forcedDark;

	// Use reactive authentication state from AuthContext
	// This ensures the query re-enables when user logs in
	const { user } = useAuth();
	const isAuthenticated = !!user;

	// Fetch user preferences from backend (only if authenticated)
	const { data: userPreferences } = useQuery({
		queryKey: ["userPreferences"],
		queryFn: () => userPreferencesAPI.get().then((res) => res.data),
		enabled: isAuthenticated, // Only run query if user is authenticated
		retry: 1,
		staleTime: 5 * 60 * 1000, // 5 minutes
	});

	// Sync with user preferences from backend or user object from login
	useEffect(() => {
		const preferredTheme =
			userPreferences?.theme_preference || user?.theme_preference;
		if (preferredTheme) {
			setTheme(preferredTheme);
			localStorage.setItem("theme", preferredTheme);
		}
	}, [userPreferences, user?.theme_preference]);

	useEffect(() => {
		const preferred = userPreferences?.ui_style ?? user?.ui_style;
		if (UI_STYLES.includes(preferred)) {
			setUiStyleState(preferred);
		}
	}, [userPreferences?.ui_style, user?.ui_style]);

	useEffect(() => {
		const preferred = userPreferences?.reduce_motion ?? user?.reduce_motion;
		if (typeof preferred === "boolean") {
			setReduceMotionState(preferred);
		}
	}, [userPreferences?.reduce_motion, user?.reduce_motion]);

	useLayoutEffect(() => {
		// Apply theme to document
		if (isDark) {
			document.documentElement.classList.add("dark");
		} else {
			document.documentElement.classList.remove("dark");
		}

		// Save to localStorage
		localStorage.setItem("theme", theme);
	}, [theme, isDark]);

	useLayoutEffect(() => {
		document.documentElement.dataset.uiStyle = uiStyle;
		writeStorage("uiStyle", uiStyle);
	}, [uiStyle]);

	useLayoutEffect(() => {
		if (!isAuthenticated) clearShellVars(document.documentElement);
	}, [isAuthenticated]);

	useLayoutEffect(() => {
		const root = document.documentElement;
		if (reduceMotion) {
			root.dataset.reduceMotion = "true";
		} else {
			delete root.dataset.reduceMotion;
		}
		writeStorage("reduceMotion", String(reduceMotion));
	}, [reduceMotion]);

	const savePreference = async (patch) => {
		try {
			await userPreferencesAPI.update(patch);
			queryClient.setQueryData(["userPreferences"], (prev) =>
				prev ? { ...prev, ...patch } : prev,
			);
		} catch (error) {
			console.error("Failed to save appearance preference:", error);
		}
	};

	const toggleTheme = async () => {
		const newTheme = theme === "light" ? "dark" : "light";
		setTheme(newTheme);

		// Save to backend
		try {
			await userPreferencesAPI.update({ theme_preference: newTheme });
		} catch (error) {
			console.error("Failed to save theme preference:", error);
			// Theme is already set locally, so user still sees the change
		}
	};

	const setUiStyle = async (next) => {
		const value = normaliseUiStyle(next);
		setUiStyleState(value);
		await savePreference({ ui_style: value });
	};

	const setReduceMotion = async (next) => {
		const value = Boolean(next);
		setReduceMotionState(value);
		await savePreference({ reduce_motion: value });
	};

	const value = {
		theme,
		toggleTheme,
		isDark,
		setForcedDark,
		uiStyle,
		setUiStyle,
		isGlass: uiStyle === "glass",
		reduceMotion,
		setReduceMotion,
	};

	return (
		<ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
	);
};
