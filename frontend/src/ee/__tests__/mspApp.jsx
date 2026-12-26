import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { AxiosError } from "axios";
import { MemoryRouter, useLocation } from "react-router-dom";
import { vi } from "vitest";
import App from "../../App";
import api from "../../utils/api";
import {
	registerPrefetchClient,
	registerPrefetchPermissions,
} from "../../utils/routePrefetch";

const Address = () => {
	const { pathname, search } = useLocation();
	return <output data-testid="address">{`${pathname}${search}`}</output>;
};

export const address = () => screen.getByTestId("address").textContent;

export const pageText = () => {
	const page = document.body.cloneNode(true);
	for (const node of page.querySelectorAll('[data-testid="address"]')) {
		node.remove();
	}
	return page.textContent;
};

export const connectServer = (server) => {
	api.defaults.adapter = async (config) => {
		const { status, data } = server.answer(
			config.method,
			`/api/v1${config.url}`,
			config.data && JSON.parse(config.data),
			config.params,
		);
		const response = { status, data, headers: {}, config, statusText: "" };
		if (status < 400) return response;
		throw new AxiosError("Request failed", "ERR", config, {}, response);
	};
	vi.stubGlobal(
		"fetch",
		vi.fn(async (url, { method = "GET", body } = {}) => {
			const { status, data } = server.answer(
				method,
				String(url),
				body && JSON.parse(body),
			);
			return new Response(JSON.stringify(data), {
				status,
				headers: { "Content-Type": "application/json" },
			});
		}),
	);
};

export const openApp = (server, path = "/") => {
	connectServer(server);
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false, staleTime: 60 * 1000 } },
	});
	registerPrefetchClient(client);
	registerPrefetchPermissions(null);
	const view = render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={[path]}>
				<App />
				<Address />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return { ...view, client };
};
