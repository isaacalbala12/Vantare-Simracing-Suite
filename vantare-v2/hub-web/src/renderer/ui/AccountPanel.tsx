import { type ReactNode, useId, useState } from "react";
import type {
  AccountRequest,
  AccountView,
  Product,
} from "../../contract/generated/account";
import { accountOptions } from "../../contract/generated/account";
import type { ReleaseNote } from "../../contract/generated/updates";
import { Icon } from "../assets/icons/Icon";
import {
  accountModules,
  type FoundersLanguage,
  foundersCopy,
  foundersLanguages,
  licenseDate,
  licenseTime,
  accountText as text,
} from "../i18n/account.es";
import { Button } from "./Button";
import { Avatar } from "./Data";
import { initials } from "./initials";
import "./account-panel.css";
export interface AccountPanelProps {
  value: AccountView;
  pending: boolean;
  pendingMethod?: AccountRequest["method"];
  demo: boolean;
  act: (request: AccountRequest) => Promise<void>;
  error?: string;
}
export function AccountNotice({ children }: { children: ReactNode }) {
  return (
    <p className="v-account-notice" role="status">
      {children}
    </p>
  );
}
export function AccountPanel({
  value,
  pending,
  pendingMethod,
  demo,
  act,
  error,
  news = [],
  newsError,
  newsLoading = false,
  onNewsReload,
  tester = false,
  strategyOpen = false,
  children,
}: {
  news?: readonly ReleaseNote[];
  newsError?: string;
  newsLoading?: boolean;
  onNewsReload?: () => void;
  // the signed tester right: «Funciones en pruebas» is offered to this account
  tester?: boolean;
  // «Estrategia» is open for this tester (beta on): the host still says «soon»
  strategyOpen?: boolean;
  /** Sesión, dispositivo y soporte, al final de la misma columna. */
  children?: ReactNode;
} & AccountPanelProps) {
  const actionDescription = useId();
  const purchaseDescription = useId();
  const [language, setLanguage] = useState<FoundersLanguage>("ES");
  const copy = foundersCopy[language];
  const signedIn = value.session === "signedIn";
  const known = signedIn || value.session === "needsSignIn";
  const verified = value.verified && !value.blocked;
  // The host signs the tester role and computes the status; nothing is compared here.
  const license = value.license;
  const testerAccess = license?.tester === true;
  const plan =
    value.plan.kind === "founders"
      ? copy.owned
      : value.plan.kind === "denied"
        ? value.plan.text
        : value.plan.kind === "verified"
          ? text.verified
          : text.unverified;
  const label = value.name || (known ? text.connected : text.signedOut);
  const purchaseReason = !signedIn
    ? text.buySignedOut
    : value.plan.kind === "founders"
      ? text.foundersOwned
      : value.purchase.waiting
        ? text.purchaseWaiting
        : pending
          ? text.busy
          : undefined;
  const actionReason = demo
    ? text.demoDisabled
    : pending
      ? text.busy
      : !value.configured
        ? text.notConfigured
        : "";
  const purchases: Record<Product, string> = {
    proMonthly: text.monthly,
    proAnnual: text.annual,
    founders: copy.button,
  };
  const action = (request: AccountRequest) => {
    if (!pending && !demo) void act(request);
  };
  return (
    <div className={`v-account-page${demo ? " is-demo" : ""}`}>
      <span className="v-sr-only" id={actionDescription}>
        {actionReason}
      </span>
      {error && <AccountNotice>{error}</AccountNotice>}
      {value.error && value.error !== error && (
        <AccountNotice>{value.error}</AccountNotice>
      )}
      {value.notice && value.notice !== value.error && (
        <AccountNotice>{value.notice}</AccountNotice>
      )}
      {license?.untilMs != null && license.status !== "active" && (
        <AccountNotice>
          {license.status === "grace"
            ? text.grace(licenseTime(license.untilMs))
            : text.expiring(licenseDate(license.untilMs))}
        </AccountNotice>
      )}
      <section className="v-account-hero" aria-label={label}>
        <div className="v-account-avatar">
          <Avatar
            label={label}
            initials={initials(value.name)}
            src={value.photo ?? undefined}
          />
        </div>
        <div className="v-account-identity">
          <h1>{label}</h1>
          <p>{demo ? text.privateEmail : text.sessionHelp}</p>
          <span className={`v-account-pill${verified ? " is-success" : ""}`}>
            {verified ? (testerAccess ? text.testerAccess : text.active) : plan}
          </span>
          <div className="v-account-photo-actions">
            {!demo && signedIn && (
              <>
                {value.portal && (
                  <Button
                    size="sm"
                    disabled={pending}
                    aria-describedby={actionDescription}
                    onClick={() =>
                      action({ method: "account.portal", page: "profile" })
                    }
                  >
                    {text.photo}
                  </Button>
                )}
                <Button
                  size="sm"
                  disabled={pending}
                  aria-describedby={actionDescription}
                  onClick={() => action({ method: "account.photoRefresh" })}
                >
                  {text.refreshPhoto}
                </Button>
              </>
            )}
          </div>
        </div>
        <div className="v-account-identity-actions">
          <Button
            size="sm"
            disabled={pending}
            aria-describedby={actionDescription}
            aria-disabled={demo || undefined}
            tabIndex={demo ? -1 : undefined}
            onClick={() => action({ method: "account.check" })}
          >
            {pending && pendingMethod === "account.check"
              ? text.checking
              : text.check}
          </Button>
          {/* A tester never sees a purchase: the buttons are removed, not disabled. */}
          {!demo &&
            !testerAccess &&
            accountOptions.products.map((product) => (
              <Button
                key={product}
                size="sm"
                disabled={Boolean(purchaseReason)}
                aria-describedby={purchaseDescription}
                onClick={() => action({ method: "account.purchase", product })}
              >
                {purchases[product]}
              </Button>
            ))}
          {!demo && !testerAccess && (
            <div className="v-account-checkout-note" id={purchaseDescription}>
              <p>{text.checkoutNotice}</p>
              {purchaseReason && <p>{purchaseReason}</p>}
            </div>
          )}
          {known || demo ? (
            <Button
              size="sm"
              disabled={pending}
              aria-describedby={actionDescription}
              aria-disabled={demo || undefined}
              tabIndex={demo ? -1 : undefined}
              onClick={() => action({ method: "account.logout" })}
            >
              {pendingMethod === "account.logout" || value.gate === "loggingOut"
                ? text.loggingOut
                : text.logout}
            </Button>
          ) : (
            <Button
              size="sm"
              disabled={pending || !value.configured}
              aria-describedby={actionDescription}
              onClick={() => action({ method: "account.choose" })}
            >
              {text.login}
            </Button>
          )}
        </div>
      </section>
      <div className="v-account-purchase">
        {value.purchase.message && (
          <>
            <AccountNotice>{value.purchase.message}</AccountNotice>
            {value.purchase.waiting && (
              <Button
                size="sm"
                disabled={pending}
                aria-describedby={actionDescription}
                onClick={() => action({ method: "account.purchaseStop" })}
              >
                {text.stopPurchase}
              </Button>
            )}
          </>
        )}
      </div>
      <div className="v-account-overview">
        <section className="v-account-card">
          <h2>{text.beta}</h2>
          <p>{testerAccess ? text.betaHelpTester : text.betaHelp}</p>
          {/* Sin verificar, el plan ya va en la cabecera. */}
          {verified && plan !== text.verified && (
            <span className="v-account-pill">{plan}</span>
          )}
          {!testerAccess && (
            <div
              className="v-account-founders"
              lang={foundersLanguages[language]}
            >
              <strong>{copy.button}</strong>
              <p>{copy.included}</p>
              <p>{copy.subscription}</p>
              <div>
                {(Object.keys(foundersCopy) as FoundersLanguage[]).map(
                  (lang) => (
                    <Button
                      key={lang}
                      size="sm"
                      lang={foundersLanguages[lang]}
                      aria-pressed={language === lang}
                      onClick={() => setLanguage(lang)}
                    >
                      {lang}
                    </Button>
                  ),
                )}
              </div>
            </div>
          )}
        </section>
        <section className="v-account-card v-account-contribution">
          <h2>{testerAccess ? text.contributionTester : text.contribution}</h2>
          <p>
            {testerAccess ? text.contributionHelpTester : text.contributionHelp}
          </p>
        </section>
      </div>
      <section className="v-account-card v-account-modules">
        <h2 className="v-account-card-title">
          <Icon name="v-studio" />
          {text.modules}
        </h2>
        <p>{tester ? text.modulesHelpTester : text.modulesHelp}</p>
        <div>
          {value.modules.map((module) => {
            const copy = accountModules[module.id];
            return (
              <div className="v-account-module" key={module.id}>
                <span className="v-account-module-icon">
                  <Icon name={copy.icon} />
                </span>
                <div>
                  <strong>{copy.title}</strong>
                  <p>{copy.description}</p>
                </div>
                <span
                  className={`v-account-pill${module.status === "included" ? " is-success" : ""}`}
                >
                  {module.status === "included"
                    ? text.included
                    : module.status === "soon"
                      ? module.id === "strategy" && strategyOpen
                        ? text.inTesting
                        : text.soon
                      : text.unverified}
                </span>
              </div>
            );
          })}
        </div>
      </section>
      <section className="v-account-card">
        <h2 className="v-account-card-title">
          <Icon name="v-download" />
          {text.news}
        </h2>
        {newsError ? (
          <>
            <AccountNotice>{newsError}</AccountNotice>
            {onNewsReload && (
              <Button busy={newsLoading} onClick={onNewsReload}>
                {newsLoading ? text.newsLoading : text.reload}
              </Button>
            )}
          </>
        ) : newsLoading ? (
          <p role="status">{text.newsLoading}</p>
        ) : news.length ? (
          news.map((note) => (
            <div className="v-account-news" key={`${note.channel}:${note.tag}`}>
              <strong>{note.title}</strong>
              <p>{note.summary}</p>
            </div>
          ))
        ) : (
          <p>{text.noNews}</p>
        )}
      </section>
      {children}
    </div>
  );
}
