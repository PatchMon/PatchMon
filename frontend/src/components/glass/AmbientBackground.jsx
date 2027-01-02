import { useColorTheme } from "../../contexts/ColorThemeContext";
import { useTheme } from "../../contexts/ThemeContext";
import { ambientColours } from "../../utils/glassStyle";

const AmbientBackground = () => {
	const { isGlass, isDark } = useTheme();
	const { themeConfig } = useColorTheme();

	if (!isGlass) return null;

	return (
		<div aria-hidden="true" className="glass-ambient">
			{ambientColours(themeConfig, isDark).map((colour, i) => (
				<span
					// biome-ignore lint/suspicious/noArrayIndexKey: fixed-length decorative list
					key={i}
					className={`glass-ambient-blob glass-ambient-blob-${i + 1}`}
					style={{ "--blob-colour": colour }}
				/>
			))}
		</div>
	);
};

export default AmbientBackground;
