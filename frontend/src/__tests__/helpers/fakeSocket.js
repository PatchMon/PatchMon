export class FakeSocket {
	static instances = [];
	constructor(url) {
		this.url = url;
		this.closed = false;
		FakeSocket.instances.push(this);
	}
	open() {
		this.onopen?.();
	}
	emit(msg) {
		this.onmessage?.({ data: JSON.stringify(msg) });
	}
	close() {
		if (this.closed) return;
		this.closed = true;
		this.onclose?.();
	}
}
