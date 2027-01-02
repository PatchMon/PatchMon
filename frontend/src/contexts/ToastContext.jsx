import { AlertTriangle, CheckCircle, Info, X, XCircle } from "lucide-react";
import {
	createContext,
	useCallback,
	useContext,
	useEffect,
	useState,
} from "react";

const ToastContext = createContext(null);

export function ToastProvider({ children }) {
	const [toasts, setToasts] = useState([]);

	const addToast = useCallback((message, type = "info", duration = 5000) => {
		const id = Date.now() + Math.random();
		setToasts((prev) => [...prev, { id, message, type, duration }]);
		return id;
	}, []);

	const removeToast = useCallback((id) => {
		setToasts((prev) => prev.filter((t) => t.id !== id));
	}, []);

	const success = useCallback(
		(message, duration) => addToast(message, "success", duration),
		[addToast],
	);
	const error = useCallback(
		(message, duration) => addToast(message, "error", duration),
		[addToast],
	);
	const warning = useCallback(
		(message, duration) => addToast(message, "warning", duration),
		[addToast],
	);
	const info = useCallback(
		(message, duration) => addToast(message, "info", duration),
		[addToast],
	);

	return (
		<ToastContext.Provider
			value={{ addToast, removeToast, success, error, warning, info }}
		>
			{children}
			<ToastContainer toasts={toasts} onRemove={removeToast} />
		</ToastContext.Provider>
	);
}

function ToastContainer({ toasts, onRemove }) {
	return (
		<div
			role="status"
			aria-atomic="false"
			className="fixed bottom-4 right-4 z-[130] flex flex-col gap-2 max-w-sm"
		>
			{toasts.map((toast) => (
				<Toast key={toast.id} toast={toast} onRemove={onRemove} />
			))}
		</div>
	);
}

const TOAST_TONES = {
	success: {
		Icon: CheckCircle,
		icon: "text-success-600 dark:text-success-400",
		accent: "bg-success-500",
	},
	error: {
		Icon: XCircle,
		icon: "text-danger-600 dark:text-danger-400",
		accent: "bg-danger-500",
	},
	warning: {
		Icon: AlertTriangle,
		icon: "text-warning-600 dark:text-warning-400",
		accent: "bg-warning-500",
	},
	info: {
		Icon: Info,
		icon: "text-primary-600 dark:text-primary-400",
		accent: "bg-primary-500",
	},
};

function Toast({ toast, onRemove }) {
	const tone = TOAST_TONES[toast.type] || TOAST_TONES.info;
	const { Icon } = tone;
	const { id, duration } = toast;

	useEffect(() => {
		if (!(duration > 0)) return undefined;
		const timer = setTimeout(() => onRemove(id), duration);
		return () => clearTimeout(timer);
	}, [id, duration, onRemove]);

	return (
		<div
			data-toast-type={toast.type}
			className="toast-surface relative flex items-start gap-3 overflow-hidden rounded-lg p-4 pl-5 animate-slide-in"
		>
			<span
				aria-hidden="true"
				className={`absolute inset-y-0 left-0 w-[3px] ${tone.accent}`}
			/>
			<Icon className={`h-5 w-5 flex-shrink-0 ${tone.icon}`} />
			<p className="flex-1 text-sm text-secondary-900 dark:text-white">
				{toast.message}
			</p>
			<button
				type="button"
				aria-label="Dismiss"
				onClick={() => onRemove(id)}
				className="-m-3 inline-flex min-h-[44px] min-w-[44px] flex-shrink-0 items-center justify-center text-secondary-500 hover:text-secondary-700 dark:text-secondary-300 dark:hover:text-white transition-colors md:m-0 md:min-h-0 md:min-w-0"
			>
				<X className="h-4 w-4" />
			</button>
		</div>
	);
}

export function useToast() {
	const context = useContext(ToastContext);
	if (!context) {
		throw new Error("useToast must be used within a ToastProvider");
	}
	return context;
}
