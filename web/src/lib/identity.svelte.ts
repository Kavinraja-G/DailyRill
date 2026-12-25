import { ApiError, whenUnsure } from './api';

/**
 * Before changes to what protects accounts, the server wants a login from the
 * last minutes. This opens the dialog for it and waits for the answer.
 */
class Identity {
	asking = $state(false);
	#answer?: { yes: () => void; no: (e: Error) => void };
	#waiting?: Promise<void>;

	ask = () =>
		(this.#waiting ??= new Promise<void>((yes, no) => {
			this.#answer = { yes, no };
			this.asking = true;
		}).finally(() => {
			this.asking = false;
			this.#waiting = undefined;
		}));
	confirmed = () => this.#answer?.yes();
	cancel = () => this.#answer?.no(new ApiError('not_confirmed', 'Nothing was changed, because you did not confirm that it is you.'));
}
export const identity = new Identity();
whenUnsure(identity.ask);
