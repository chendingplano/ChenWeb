// A request from another page to open a harness session in Chat. The
// Harness Sessions page sets it; Chat takes it once it has loaded, because
// Chat may not be mounted yet when the request is made.
export type ChatOpenRequest = { harness: string; sessionId: string; title: string };

class ChatOpen {
	request = $state<ChatOpenRequest | null>(null);

	ask(request: ChatOpenRequest) {
		this.request = request;
	}

	take(): ChatOpenRequest | null {
		const request = this.request;
		this.request = null;
		return request;
	}
}

export const chatOpen = new ChatOpen();
