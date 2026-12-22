import { useEffect, useRef } from "react";
import { useConfirm } from "../../contexts/ConfirmContext";

const REPLAY = "data-unsaved-guard-replay";

export const internalLinkTarget = (event, location = window.location) => {
	if (
		event.defaultPrevented ||
		event.button !== 0 ||
		event.metaKey ||
		event.ctrlKey ||
		event.shiftKey ||
		event.altKey
	) {
		return null;
	}
	const anchor = event.target?.closest?.("a[href]");
	if (!anchor || anchor.hasAttribute("download")) return null;
	if (anchor.target && anchor.target !== "_self") return null;
	const url = new URL(anchor.href, location.href);
	if (url.origin !== location.origin) return null;
	if (url.pathname === location.pathname && url.search === location.search) {
		return null;
	}
	return `${url.pathname}${url.search}${url.hash}`;
};

export const useUnsavedChangesGuard = (
	active,
	message = "This policy has changes that are not saved.",
	{
		title = "Leave without saving?",
		confirmLabel = "Leave without saving",
	} = {},
) => {
	const confirm = useConfirm();
	const latest = useRef({ confirm, message, title, confirmLabel });
	latest.current = { confirm, message, title, confirmLabel };

	useEffect(() => {
		if (!active) return undefined;
		const onClick = async (event) => {
			if (event.target?.closest?.(`[${REPLAY}]`)) return;
			const to = internalLinkTarget(event);
			if (!to) return;
			const anchor = event.target.closest("a[href]");
			event.preventDefault();
			event.stopPropagation();
			const leave = await latest.current.confirm({
				title: latest.current.title,
				subtitle: null,
				message: latest.current.message,
				confirmLabel: latest.current.confirmLabel,
				cancelLabel: "Keep editing",
			});
			if (leave && anchor.isConnected) {
				anchor.setAttribute(REPLAY, "");
				try {
					anchor.click();
				} finally {
					anchor.removeAttribute(REPLAY);
				}
			}
		};
		const onBeforeUnload = (event) => {
			event.preventDefault();
			event.returnValue = "";
		};
		document.addEventListener("click", onClick, true);
		window.addEventListener("beforeunload", onBeforeUnload);
		return () => {
			document.removeEventListener("click", onClick, true);
			window.removeEventListener("beforeunload", onBeforeUnload);
		};
	}, [active]);
};
