import { useEffect, useState } from "react";
import { buildRunStreamURL } from "../utils/patchingApi";
import { tailOutput } from "../utils/patchRun";
import { useStableCallback } from "./useStableCallback";

/**
 * Follows a patch run's live output over its WebSocket while `enabled`.
 * With a `limit`, only the newest `limit` characters are kept.
 * `hasFailed` is true once the socket closed without the run having ended.
 */
export const useRunOutputStream = (runId, { enabled, limit, onDone } = {}) => {
	const [output, setOutput] = useState("");
	const [lastOutputAt, setLastOutputAt] = useState(null);
	const [isOpen, setIsOpen] = useState(false);
	const [hasFailed, setHasFailed] = useState(false);
	const handleDone = useStableCallback(() => onDone?.());

	// biome-ignore lint/correctness/useExhaustiveDependencies: another run starts with an empty buffer.
	useEffect(() => {
		setOutput("");
		setLastOutputAt(null);
	}, [runId]);

	useEffect(() => {
		if (!runId || !enabled) return undefined;
		const ws = new WebSocket(buildRunStreamURL(runId));
		let left = false;
		let ended = false;
		setHasFailed(false);

		ws.onopen = () => {
			if (!left) setIsOpen(true);
		};
		ws.onmessage = (event) => {
			if (left) return;
			let msg;
			try {
				msg = JSON.parse(event.data);
			} catch {
				return;
			}
			if (!msg || typeof msg !== "object") return;
			switch (msg.type) {
				case "snapshot":
					setOutput(tailOutput(msg.shell_output || "", limit));
					break;
				case "chunk":
					if (typeof msg.chunk === "string" && msg.chunk.length > 0) {
						setOutput((prev) => tailOutput(prev + msg.chunk, limit));
						setLastOutputAt(Date.now());
					}
					break;
				case "done":
					ended = true;
					ws.close();
					handleDone();
					break;
				default:
					break;
			}
		};
		ws.onclose = () => {
			if (left) return;
			setIsOpen(false);
			if (!ended) setHasFailed(true);
		};

		return () => {
			left = true;
			setIsOpen(false);
			ws.close();
		};
	}, [runId, enabled, limit, handleDone]);

	return { output, lastOutputAt, isOpen, hasFailed };
};
