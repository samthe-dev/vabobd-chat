import type { Metadata } from "next";
import type { ReactNode } from "react";
import { AuthProvider } from "@/lib/auth-context";

export const metadata: Metadata = {
  description: "vabobd chat — a 1:1 messenger web app",
  manifest: "/manifest.webmanifest",
  title: "vabobd chat",
};

export const viewport = {
  themeColor: "#111827",
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <head>
        <link rel="manifest" href="/manifest.webmanifest" />
      </head>
      <body
        style={{
          backgroundColor: "#ffffff",
          color: "#111827",
          fontFamily:
            "system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif",
          margin: 0,
        }}
      >
        <AuthProvider>
          {children}
          <script
            dangerouslySetInnerHTML={{
              __html: `if ('serviceWorker' in navigator) { window.addEventListener('load', function () { navigator.serviceWorker.register('/sw.js').catch(function (err) { console.warn('Service worker registration failed:', err); }); }); }`,
            }}
          />
        </AuthProvider>
      </body>
    </html>
  );
}
