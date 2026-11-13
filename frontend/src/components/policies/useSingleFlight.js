import { useCallback, useRef } from "react";

export const useSingleFlight = () => {
	const busy = useRef(false);
	return useCallback((mutation, variables) => {
		if (busy.current) return;
		busy.current = true;
		mutation.mutate(variables, {
			onSettled: () => {
				busy.current = false;
			},
		});
	}, []);
};
