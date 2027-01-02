export const saveBlob = (blob, name) => {
	const url = URL.createObjectURL(
		new Blob([blob], { type: "application/octet-stream" }),
	);
	const link = document.createElement("a");
	link.href = url;
	link.download = name;
	document.body.appendChild(link);
	link.click();
	link.remove();
	setTimeout(() => URL.revokeObjectURL(url), 0);
};

const filenameFromDisposition = (header) => {
	if (!header) return null;
	const match = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i.exec(header);
	return match ? decodeURIComponent(match[1]) : null;
};

export const saveBlobResponse = (response, fallbackName, forceName = false) => {
	const filename =
		(!forceName &&
			filenameFromDisposition(response.headers?.["content-disposition"])) ||
		fallbackName;
	const url = window.URL.createObjectURL(new Blob([response.data]));
	const a = document.createElement("a");
	a.href = url;
	a.download = filename;
	document.body.appendChild(a);
	a.click();
	a.remove();
	window.URL.revokeObjectURL(url);
	return filename;
};

export const blobErrorMessage = async (err, fallback) => {
	const data = err?.response?.data;
	if (data instanceof Blob) {
		try {
			const parsed = JSON.parse(await data.text());
			if (parsed?.error) return parsed.error;
		} catch {}
	} else if (data?.error) {
		return data.error;
	}
	return fallback;
};
