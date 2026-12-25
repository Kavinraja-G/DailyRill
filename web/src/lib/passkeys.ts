import { api, ApiError, type Me } from './api';

export const browserHasPasskeys = () =>
	typeof PublicKeyCredential === 'function' && 'parseRequestOptionsFromJSON' in PublicKeyCredential;

const messages: Record<string, string> = {
	NotAllowedError: 'No passkey was used. Try again when you are ready.',
	InvalidStateError: 'This device already has a passkey for your account.',
	SecurityError: 'Passkeys only work at the address that this server is set up for.'
};

/** Lets the browser talk to the device, and explains what went wrong. */
async function ask(device: () => Promise<Credential | null>) {
	try {
		return { ...((await device()) as PublicKeyCredential).toJSON() };
	} catch (e) {
		throw new ApiError('passkey_failed', messages[(e as Error).name] ?? 'The passkey did not work. Try again.');
	}
}

export async function logInWithPasskey(): Promise<Me> {
	const { publicKey } = await api.startPasskeyLogin();
	return api.passkeyLogin(
		await ask(() =>
			navigator.credentials.get({
				publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(publicKey as unknown as PublicKeyCredentialRequestOptionsJSON)
			})
		)
	);
}

/** Returns recovery codes if this is the account's first second factor. */
export async function addPasskey(name: string): Promise<string[]> {
	const { publicKey } = await api.startPasskey();
	return api.addPasskey(
		name,
		await ask(() =>
			navigator.credentials.create({
				publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(publicKey as unknown as PublicKeyCredentialCreationOptionsJSON)
			})
		)
	);
}
