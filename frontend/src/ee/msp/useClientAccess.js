import { useCallback, useEffect, useState } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { CLIENT_ACCESS_REFUSED_EVENT, NOT_ASSIGNED_CODE } from "./clientAccess";

export const useClientAccess = () => {
	const userId = useAuth().user?.id;
	const [refusedFor, setRefusedFor] = useState(null);
	const clear = useCallback(() => setRefusedFor(null), []);

	useEffect(() => {
		const onRefused = ({ detail }) =>
			setRefusedFor({ userId, waiting: detail === NOT_ASSIGNED_CODE });
		window.addEventListener(CLIENT_ACCESS_REFUSED_EVENT, onRefused);
		return () =>
			window.removeEventListener(CLIENT_ACCESS_REFUSED_EVENT, onRefused);
	}, [userId]);

	return {
		refused: refusedFor !== null && refusedFor.userId === userId,
		waiting: refusedFor?.waiting === true,
		clear,
	};
};
