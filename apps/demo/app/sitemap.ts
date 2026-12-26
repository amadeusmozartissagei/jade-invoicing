import type { MetadataRoute } from "next"
import { site } from "@/lib/site"

export default function sitemap(): MetadataRoute.Sitemap {
  const languages = { en: new URL("/", site).href, ja: new URL("/ja", site).href }
  return Object.values(languages).map((url) => ({ url, alternates: { languages } }))
}
