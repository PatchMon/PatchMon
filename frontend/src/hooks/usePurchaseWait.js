import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { useAuth } from "../contexts/AuthContext";
import {
	licenseEntitlementsQuery,
	licenseStatusQuery,
	licenseSupportQuery,
} from "../queries/pageQueries";
import { licenseAPI } from "../utils/api";
import { LICENSE_QUERY_KEY } from "../utils/license";

export const WAIT_POLL_MS = 15 * 1000;
export const WAIT_LIMIT_MS = 10 * 60 * 1000;
export const WAIT_MAX_REFRESHES = 3;

const SOURCES = [
	{
		name: "entitlements",
		query: licenseEntitlementsQuery,
		mark: (e) => [e?.plan || null, e?.licence_id || null],
	},
	{
		name: "status",
		query: licenseStatusQuery,
		permission: "can_manage_license",
		mark: (s) => [
			s?.licence?.plan ?? null,
			s?.licence?.licence_id ?? null,
			s?.support_tier ?? null,
			s?.seats?.max_hosts ?? null,
			(s?.limits ?? []).map((l) => [l.key, l.limit ?? null]),
		],
	},
	{
		name: "support",
		query: licenseSupportQuery,
		permission: "can_use_support",
		mark: (s) => [s?.support_tier ?? null],
	},
];

const isVisible = () => document.visibilityState !== "hidden";

export const usePurchaseWait = () => {
	const queryClient = useQueryClient();
	const { hasPermission } = useAuth();
	const [phase, setPhase] = useState("idle");
	const [checking, setChecking] = useState(false);
	const [problem, setProblem] = useState("");
	const waitRef = useRef(null);
	const permissionRef = useRef(hasPermission);
	permissionRef.current = hasPermission;

	const check = useCallback(async () => {
		const wait = waitRef.current;
		if (!wait || wait.busy) return;
		wait.busy = true;
		setChecking(true);
		let failure = "";

		const status = queryClient.getQueryData(licenseStatusQuery.queryKey);
		if (
			wait.refreshDue &&
			wait.refreshes < WAIT_MAX_REFRESHES &&
			permissionRef.current("can_manage_license") &&
			status?.managed !== true &&
			status?.actions?.refresh === true
		) {
			wait.refreshDue = false;
			wait.refreshes += 1;
			try {
				await licenseAPI.refresh();
			} catch {
				failure = "The licence could not be refreshed.";
			}
		}

		const sources = SOURCES.filter(
			(s) => !s.permission || permissionRef.current(s.permission),
		);
		const results = await Promise.allSettled(
			sources.map((s) =>
				queryClient.fetchQuery({ ...s.query, staleTime: 0, retry: false }),
			),
		);
		if (waitRef.current !== wait) return;

		let changed = false;
		results.forEach((result, i) => {
			if (result.status !== "fulfilled") {
				failure ||= "Your plan could not be checked.";
				return;
			}
			const { name, mark } = sources[i];
			const next = JSON.stringify(mark(result.value));
			if (wait.marks[name] === undefined) wait.marks[name] = next;
			else if (wait.marks[name] !== next) changed = true;
		});

		wait.busy = false;
		setChecking(false);
		setProblem(changed ? "" : failure);
		if (changed) {
			waitRef.current = null;
			setPhase("changed");
			queryClient.invalidateQueries({ queryKey: LICENSE_QUERY_KEY });
		}
	}, [queryClient]);

	const start = useCallback(() => {
		if (waitRef.current && Date.now() < waitRef.current.deadline) return;
		const marks = {};
		for (const { name, query, mark } of SOURCES) {
			const data = queryClient.getQueryData(query.queryKey);
			if (data !== undefined) marks[name] = JSON.stringify(mark(data));
		}
		waitRef.current = {
			marks,
			deadline: Date.now() + WAIT_LIMIT_MS,
			refreshes: 0,
			refreshDue: false,
			busy: false,
		};
		setChecking(false);
		setProblem("");
		setPhase("waiting");
	}, [queryClient]);

	const dismiss = useCallback(() => {
		waitRef.current = null;
		setChecking(false);
		setProblem("");
		setPhase("idle");
	}, []);

	useEffect(() => {
		if (phase !== "waiting") return undefined;
		let away = false;

		const tick = async () => {
			const wait = waitRef.current;
			if (!wait || !isVisible()) return;
			const expired = Date.now() >= wait.deadline;
			if (!expired || wait.refreshDue) await check();
			if (expired && waitRef.current === wait) setPhase("stopped");
		};
		const leave = () => {
			away = true;
		};
		const comeBack = () => {
			if (!away || !isVisible() || !waitRef.current) return;
			away = false;
			waitRef.current.refreshDue = true;
			tick();
		};
		const onVisibility = () => (isVisible() ? comeBack() : leave());

		const timer = setInterval(tick, WAIT_POLL_MS);
		document.addEventListener("visibilitychange", onVisibility);
		window.addEventListener("blur", leave);
		window.addEventListener("focus", comeBack);
		return () => {
			clearInterval(timer);
			document.removeEventListener("visibilitychange", onVisibility);
			window.removeEventListener("blur", leave);
			window.removeEventListener("focus", comeBack);
		};
	}, [phase, check]);

	useEffect(
		() => () => {
			waitRef.current = null;
		},
		[],
	);

	return { phase, checking, problem, start, checkNow: check, dismiss };
};
