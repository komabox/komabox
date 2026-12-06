import { ContentRating, SourceInfo, SourceIntents } from "@paperback/types";

export default {
  name: "Komabox",
  description: "Self-hosted Nyaa-first P2P and Debrid manga streaming server",
  version: "1.0.0",
  icon: "icon.png",
  language: "multi",
  contentRating: ContentRating.EVERYONE,
  badges: [
    { label: "Self-Hosted", textColor: "#FFFFFF", backgroundColor: "#6366F1" },
  ],
  capabilities: [
    SourceIntents.DISCOVER_SECIONS,
    SourceIntents.MANGA_CHAPTERS,
    SourceIntents.MANGA_SEARCH,
    SourceIntents.SETTINGS_UI,
  ],
  developers: [
    {
      name: "Komabox",
      website: "https://github.com/eridil3/komabox",
    },
  ],
} satisfies SourceInfo;
