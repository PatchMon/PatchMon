import { useEffect, useState } from "react";
import { flushSync } from "react-dom";

// The browser can keep a page for the back button and show it again, to somebody else, before any code runs.
const HiddenWhileAway = ({ children }) => {
	const [away, setAway] = useState(false);
	useEffect(() => {
		const hide = () => flushSync(() => setAway(true));
		const show = () => setAway(false);
		window.addEventListener("pagehide", hide);
		window.addEventListener("pageshow", show);
		return () => {
			window.removeEventListener("pagehide", hide);
			window.removeEventListener("pageshow", show);
		};
	}, []);
	return away ? null : children;
};

export default HiddenWhileAway;
