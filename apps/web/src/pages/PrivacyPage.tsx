import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { LogoMark } from "@/components/Logo";

export const PRIVACY_PATH = "/privacy";

const CONTACT_EMAIL = "gumpwang2016@gmail.com";
const EFFECTIVE_DATE = "November 29, 2026";

/** The Google sign-in data that the server keeps for a user. */
const GOOGLE_DATA = [
  { item: "Google account ID", use: "Links your Google account to your cotask account, so that you can sign in." },
  { item: "Email address", use: "Identifies your account, decides if you can sign up, and shows to the members of your teams." },
  { item: "Name", use: "Shows who wrote a message or moved a task to the members of your teams." },
  { item: "Profile picture", use: "Shows next to your name. cotask keeps the URL of the picture, not the image." },
];

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-2.5">
      <h2 className="font-display text-[18px] font-semibold text-[var(--color-fg-strong)]">{title}</h2>
      <div className="space-y-2.5 text-[13.5px] leading-relaxed text-[var(--color-muted)]">{children}</div>
    </section>
  );
}

function ContactLink() {
  return (
    <a href={`mailto:${CONTACT_EMAIL}`} className="font-medium text-[var(--color-accent)] hover:underline">
      {CONTACT_EMAIL}
    </a>
  );
}

/**
 * The privacy policy, `/privacy`. It is public: Google asks for its URL
 * before a Google sign-in app goes to production.
 */
export function PrivacyPage() {
  return (
    <div className="atmosphere min-h-full">
      <article className="mx-auto w-full max-w-[42rem] space-y-8 px-5 py-12 animate-rise">
        <header className="space-y-4">
          <Link to="/" aria-label="cotask" className="inline-block">
            <LogoMark size={36} />
          </Link>
          <div className="space-y-1.5">
            <h1 className="font-display text-[28px] font-semibold leading-tight text-[var(--color-fg-strong)]">
              Privacy policy
            </h1>
            <p className="text-[12.5px] text-[var(--color-faint)]">Effective {EFFECTIVE_DATE}</p>
          </div>
          <p className="text-[13.5px] leading-relaxed text-[var(--color-muted)]">
            This policy tells what data cotask (<span className="text-[var(--color-fg)]">cotask.gumpw.com</span>)
            keeps about you, why, and how you can delete it.
          </p>
        </header>

        <Section title="Data from Google sign-in">
          <p>
            When you continue with Google, cotask asks Google only for the <code>openid</code>, <code>email</code> and{" "}
            <code>profile</code> scopes. cotask keeps this data:
          </p>
          <dl className="divide-y divide-[var(--color-hairline)] rounded-lg border border-[var(--color-border)] bg-[var(--color-surface)]">
            {GOOGLE_DATA.map(({ item, use }) => (
              <div key={item} className="grid gap-1 px-4 py-3 sm:grid-cols-[11rem_1fr] sm:gap-4">
                <dt className="font-medium text-[var(--color-fg)]">{item}</dt>
                <dd>{use}</dd>
              </div>
            ))}
          </dl>
          <p>
            cotask does not get your Google password, and it does not read your Gmail, Drive, contacts or other Google
            data.
          </p>
        </Section>

        <Section title="Other data">
          <p>
            cotask keeps the data that you and your teams put in it: teams, projects, tasks, messages and files. If
            you sign up with an email and a password, cotask keeps a hash of the password, never the password.
          </p>
        </Section>

        <Section title="How cotask uses and shares data">
          <p>
            cotask uses your data only to give you the service: to sign you in and to show your work to the members
            of your teams. cotask does not sell your data, does not show advertising, and does not give your data to
            other parties, except when the law requires it.
          </p>
          <p>
            The use of data from Google APIs follows the{" "}
            <a
              href="https://developers.google.com/terms/api-services-user-data-policy"
              className="font-medium text-[var(--color-accent)] hover:underline"
            >
              Google API Services User Data Policy
            </a>
            , including the Limited Use requirements.
          </p>
        </Section>

        <Section title="Delete your account">
          <p>
            cotask keeps your data while you have an account. To delete your account, send an email to{" "}
            <ContactLink /> from the email address of the account. cotask then deletes your account and the data from
            Google sign-in.
          </p>
          <p>
            You can also remove the access of cotask in your Google account, at{" "}
            <a
              href="https://myaccount.google.com/connections"
              className="font-medium text-[var(--color-accent)] hover:underline"
            >
              myaccount.google.com/connections
            </a>
            .
          </p>
        </Section>

        <Section title="Contact">
          <p>
            For a question about this policy or your data, send an email to <ContactLink />.
          </p>
        </Section>
      </article>
    </div>
  );
}
