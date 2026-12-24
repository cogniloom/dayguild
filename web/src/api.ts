import type { Principal } from './types.js';

let csrf = '';

export class ApiError extends Error {
    constructor(message: string, public status: number) {
        super(message);
        this.name = 'ApiError';
    }
}

function transportError(error: unknown): never {
    if (error instanceof DOMException && error.name === 'AbortError') throw error;
    // A lost response does not prove that a mutation failed. Never retry a write
    // automatically or tell the user it is safe to submit it a second time.
    throw new ApiError('The connection was interrupted. Check the current state before retrying a change.', 0);
}

export async function request<T>(path: string, method = 'GET', data?: unknown, signal?: AbortSignal): Promise<T> {
    const headers: Record<string, string> = { Accept: 'application/json' };
    const body = data === undefined ? undefined : JSON.stringify(data);
    if (data !== undefined) headers['Content-Type'] = 'application/json';
    if (method !== 'GET' && csrf) headers['X-CSRF-Token'] = csrf;

    let response: Response;
    try {
        response = await fetch(path, { method, headers, body, credentials: 'same-origin', signal });
    } catch (error) {
        transportError(error);
    }
    // Authentication failures must clear stale credentials even when a proxy
    // returns HTML or an interrupted body instead of the usual JSON envelope.
    if (response.status === 401 && path !== '/api/auth/login') {
        csrf = '';
        authGeneration++;
        window.dispatchEvent(new CustomEvent('session-expired'));
    }
    let text: string;
    try {
        text = await response.text();
    } catch (error) {
        transportError(error);
    }
    let value: unknown;
    try {
        value = text ? JSON.parse(text) : {};
    } catch {
        throw new ApiError('The server returned an unexpected response.', response.status);
    }
    if (!response.ok) {
        const detail = value !== null && typeof value === 'object' && 'error' in value ? value.error : undefined;
        throw new ApiError(typeof detail === 'string' && detail ? detail : `Request failed (${response.status}).`, response.status);
    }
    return value as T;
}

interface SessionResponse { user: Principal; csrf: string }

export async function session(): Promise<Principal> {
    const result = await request<SessionResponse>('/api/auth/me');
    csrf = result.csrf;
    authGeneration++;
    return result.user;
}

export async function login(email: string, password: string, code = ''): Promise<Principal> {
    const result = await request<SessionResponse>('/api/auth/login', 'POST', { email, password, code });
    csrf = result.csrf;
    authGeneration++;
    return result.user;
}

export async function logout(): Promise<void> {
    await request('/api/auth/logout', 'POST', {});
    csrf = '';
    authGeneration++;
}

export const command = <T = unknown>(name: string, args: unknown = {}, signal?: AbortSignal): Promise<T> =>
    trackedCommands.has(name) ? trackedCommand<T>(name, args, signal) : request<T>('/api/v1/commands/' + encodeURIComponent(name), 'POST', args, signal);

// Only commands with the atomic server receipt contract may be retried. This
// excludes security, identity, arbitrary GitHub writes and schedule application.
export const trackedCommands = new Set([
    'bases.create', 'bases.save', 'records.save', 'records.import', 'records.batch', 'records.archive',
    'views.save', 'views.delete', 'resources.save', 'dependencies.save', 'dependencies.delete',
    'times.save', 'comments.create', 'automations.save', 'documents.save', 'baselines.create',
    'pipelines.save', 'pipelines.run', 'runs.approve', 'runs.cancel',
]);
interface TrackedReply<T> {
    receipt: { id: string };
    result: T;
    replayed: boolean;
    resultState: 'committed' | 'current';
}
let authGeneration = 0;

async function trackedCommand<T>(name: string, args: unknown, signal?: AbortSignal): Promise<T> {
    // Freeze the payload before any asynchronous work: edits while a response is
    // in flight must not change the arguments bound to this request ID.
    const envelope = { requestId: crypto.randomUUID(), operation: name, arguments: JSON.parse(JSON.stringify(args)) as unknown };
    const generation = authGeneration;
    const send = async (): Promise<T> => {
        const reply = await request<TrackedReply<T>>('/api/v1/commands/requests.execute', 'POST', envelope, signal);
        if (!reply || !reply.receipt?.id || typeof reply.replayed !== 'boolean'
            || !['committed', 'current'].includes(reply.resultState) || !Object.hasOwn(reply, 'result')) {
            throw new ApiError('The server returned an invalid operation receipt. Check Operation history before resubmitting.', 200);
        }
        if (generation !== authGeneration) {
            throw new ApiError('Your session changed while this command was in flight. Open Operation history in the original workspace to confirm it.', 409);
        }
        return reply.result;
    };
    try {
        return await send();
    } catch (error) {
        // One bounded retry, never a retry of an arbitrary write. A login change
        // must not replay a previous user's command under another identity.
        if (!(error instanceof ApiError) || ![0, 502, 503, 504].includes(error.status)
            || signal?.aborted || generation !== authGeneration) throw error;
        try {
            return await send();
        } catch (retryError) {
            if (retryError instanceof ApiError && [0, 502, 503, 504].includes(retryError.status)) {
                throw new ApiError(`Unable to confirm this change. Check Operation history using request ${envelope.requestId} before resubmitting.`, retryError.status);
            }
            throw retryError;
        }
    }
}
