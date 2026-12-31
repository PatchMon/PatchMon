import { useEffect, useLayoutEffect, useRef } from "react";
import { useRunOutputStream } from "../../hooks/useRunOutputStream";
import { LIVE_OUTPUT_LIMIT, splitOverwrittenLines } from "../../utils/patchRun";

const ValidationOutput = ({
	runId,
	hostLabel,
	running,
	reconnecting = false,
	polledOutput = "",
	finalOutput = "",
	onDone,
}) => {
	const stream = useRunOutputStream(runId, {
		enabled: running && !reconnecting,
		limit: LIVE_OUTPUT_LIMIT,
		onDone,
	});
	const paneRef = useRef(null);
	const followsEnd = useRef(running);

	const polledWhileOpen = useRef("");
	useEffect(() => {
		if (stream.isOpen) polledWhileOpen.current = polledOutput;
	}, [stream.isOpen, polledOutput]);

	const hasNewerPoll =
		!stream.isOpen && polledOutput && polledOutput !== polledWhileOpen.current;
	const useStream = stream.output && !hasNewerPoll;
	const text = running
		? (useStream ? stream.output : polledOutput) || "(No output yet)"
		: finalOutput;

	// biome-ignore lint/correctness/useExhaustiveDependencies: scrolls after every change of the text.
	useLayoutEffect(() => {
		const el = paneRef.current;
		if (el && followsEnd.current) el.scrollTop = el.scrollHeight;
	}, [text]);

	return (
		<div className="mt-2">
			{running && stream.isOpen && (
				<span className="mb-1 inline-flex items-center gap-1.5 px-2 py-0.5 rounded text-xs font-medium bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-300">
					<span className="h-1.5 w-1.5 rounded-full bg-emerald-500 animate-pulse" />
					Live
				</span>
			)}
			{running && stream.hasFailed && !stream.isOpen && (
				<p className="mb-1 text-xs text-secondary-500 dark:text-secondary-400">
					The live connection is not available. The output is refreshed every
					few seconds.
				</p>
			)}
			<pre
				ref={paneRef}
				role="log"
				aria-live="off"
				aria-label={`Validation output of ${hostLabel}`}
				onScroll={(e) => {
					const el = e.currentTarget;
					followsEnd.current =
						el.scrollHeight - (el.scrollTop + el.clientHeight) < 32;
				}}
				className="p-2 rounded bg-[#0d1117] text-[#e6edf3] text-[11px] font-mono max-h-48 overflow-auto whitespace-pre-wrap break-words"
			>
				{splitOverwrittenLines(text)}
			</pre>
		</div>
	);
};

export default ValidationOutput;
