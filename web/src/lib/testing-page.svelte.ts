// A reactive stand-in for $app/state's page, so a test can navigate.
export const page = $state({ params: {} as Record<string, string>, url: new URL('http://x/') });
