import { useEffect, useState } from "react";

export const useDeadline = (until) => {
	const [, wake] = useState(0);
	useEffect(() => {
		const left = until - Date.now();
		if (left <= 0) return undefined;
		const timer = setTimeout(() => wake((n) => n + 1), left + 100);
		return () => clearTimeout(timer);
	}, [until]);
	return Math.max(until - Date.now(), 0);
};
