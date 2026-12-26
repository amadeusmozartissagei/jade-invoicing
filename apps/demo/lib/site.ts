const host = process.env.VERCEL_PROJECT_PRODUCTION_URL

/** Where the page lives, for links that have to be absolute. Vercel sets the variable. */
export const site = new URL(host ? `https://${host}` : "http://127.0.0.1:3100")
