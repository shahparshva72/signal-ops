import { Effect, Schema } from "effect";

export class ApiError extends Schema.TaggedError<ApiError>()("ApiError", {
  status: Schema.Number,
  code: Schema.String,
}) {}

const ErrorBody = Schema.Struct({ error: Schema.String });

const send = (path: string, init?: RequestInit) =>
  Effect.tryPromise({
    // The signal aborts when the running fiber is interrupted, which is how
    // atom rebuilds and registry disposal cancel in-flight requests.
    try: (signal) => {
      const headers = new Headers(init?.headers);
      headers.set("Accept", "application/json");
      return fetch(path, { ...init, signal, credentials: "same-origin", headers });
    },
    catch: () => new ApiError({ status: 0, code: "network_unavailable" }),
  });

const invalidResponse = (response: Response) =>
  new ApiError({ status: response.status, code: "invalid_response" });

const readJson = (response: Response) =>
  Effect.tryPromise({
    try: () => response.json() as Promise<unknown>,
    catch: () => invalidResponse(response),
  });

/** Sends a same-origin request and fails with `ApiError` for any non-2xx response. */
export const request = Effect.fn("api.request")(function* (path: string, init?: RequestInit) {
  const response = yield* send(path, init);
  if (response.ok) return response;
  const code = yield* readJson(response).pipe(
    Effect.flatMap(Schema.decodeUnknownEffect(ErrorBody)),
    Effect.map((body) => body.error),
    Effect.orElseSucceed(() => "request_failed"),
  );
  return yield* new ApiError({ status: response.status, code });
});

/** Like `request`, then decodes the JSON body with `schema`. */
export const requestJson = <A>(schema: Schema.Decoder<A>, path: string, init?: RequestInit) =>
  request(path, init).pipe(
    Effect.flatMap((response) =>
      readJson(response).pipe(
        Effect.flatMap(Schema.decodeUnknownEffect(schema)),
        Effect.mapError(() => invalidResponse(response)),
      ),
    ),
  );

const Status = Schema.Struct({
  service: Schema.String,
  database: Schema.Literal("connected"),
  status: Schema.Literal("operational"),
});

export type Status = typeof Status.Type;

export const fetchStatus = requestJson(Status, "/api/status");
