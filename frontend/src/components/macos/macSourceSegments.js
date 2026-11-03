import { SiApple, SiAppstore, SiHomebrew } from "react-icons/si";

export const MAC_PACKAGE_SOURCE_SEGMENTS = [
	{ value: "all", label: "All" },
	{ value: "formula,cask", label: "Homebrew", icon: SiHomebrew },
	{ value: "app-store", label: "App Store", icon: SiAppstore },
	{ value: "macos-update", label: "macOS updates", icon: SiApple },
];
