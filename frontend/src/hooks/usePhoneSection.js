import { useEffect, useRef } from "react";
import { useLocation, useNavigationType } from "react-router-dom";

// Scrolls to the section that a link asks for, also when the same link is followed again: that replaces the address
// with an equal one. A filter in the section replaces it with another one and does not scroll.
export const usePhoneSection = (section, ref) => {
	const { key, search } = useLocation();
	const type = useNavigationType();
	const shown = useRef({});
	// biome-ignore lint/correctness/useExhaustiveDependencies: key changes when the same link is followed again
	useEffect(() => {
		const last = shown.current;
		shown.current = { section, search };
		const filtered =
			type === "REPLACE" && last.section === section && last.search !== search;
		if (section && !filtered) ref.current?.scrollIntoView?.({ block: "start" });
	}, [section, key, search, type, ref]);
};
