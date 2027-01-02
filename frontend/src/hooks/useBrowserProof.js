import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect } from "react";
import { browserView, isBrowserCode } from "../utils/accountLink";
import { browserLost, forgetPerson } from "../utils/browserProof";

export const useBrowserProof = (userId, status, code) => {
	const queryClient = useQueryClient();
	const lost = useCallback(
		(reason) => browserLost(queryClient, userId, reason),
		[queryClient, userId],
	);
	const refused = isBrowserCode(code) ? code : null;
	useEffect(() => {
		if (refused) lost(refused);
	}, [refused, lost]);
	const unproven = browserView(status?.me) !== null;
	useEffect(() => {
		if (unproven) forgetPerson(queryClient, userId);
	}, [unproven, queryClient, userId]);
	return lost;
};
