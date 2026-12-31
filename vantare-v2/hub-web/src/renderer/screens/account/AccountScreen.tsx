import { useEffect, useRef } from "react";
import type { AccountRequest } from "../../../contract/generated/account";
import { useAccount } from "../../app/AccountState";
import { useHost } from "../../app/Host";
import { useAutoLoadPilot, usePilot } from "../../app/PilotState";
import { SectionChrome } from "../../app/SectionChrome";
import { accountText, cuentaText as text } from "../../i18n/account.es";
import { Button } from "../../ui/Button";
import { Column, Note, Title } from "../../ui/cuenta/Column";
import { Delete } from "../../ui/cuenta/Delete";
import { Head } from "../../ui/cuenta/Head";
import { Pilot } from "../../ui/cuenta/Pilot";
import { Plan } from "../../ui/cuenta/Plan";
import { planKind } from "../../ui/cuenta/plan-kind";
import { Callout, Skeleton } from "../../ui/Data";
import { HoldButton } from "../../ui/HoldButton";
import { Page } from "../../ui/kit";
import { Apartado, Fila } from "../../ui/kit/Apartado";

/** Cuenta: quién soy aquí. */
export function AccountScreen() {
  const state = useAccount();
  const { hello } = useHost();
  const pilot = usePilot();
  const value = state.value;
  const signedIn = value?.session === "signedIn";
  useAutoLoadPilot(signedIn);
  // Los datos del servidor se piden al entrar y cuando algo suyo cambia.
  const want = signedIn ? `${value.purchase.waiting}:${value.deviceLimit}` : "";
  const asked = useRef("");
  const { act, pending } = state;
  useEffect(() => {
    // Sin sesión se olvida: la siguiente persona los vuelve a pedir.
    if (!want) asked.current = "";
    if (!want || pending || asked.current === want) return;
    asked.current = want;
    void act({ method: "account.refresh" });
  }, [want, pending, act]);

  if (!value)
    return (
      <Page scroll>
        <SectionChrome title={accountText.title} rail={false} />
        <Title />
        {state.error ? (
          <Callout title={state.error}>
            <Button onClick={state.reload}>{accountText.reload}</Button>
          </Callout>
        ) : (
          <Skeleton label={accountText.title} />
        )}
      </Page>
    );

  const demo = !!hello?.demo;
  const { account } = value.cloud;
  const disabled = pending || demo;
  // Al entrar se comprueba la cuenta. Con los datos ya a la vista, lo que no es
  // plan, equipo ni borrado no se apaga mientras: si se pulsa, sale al acabar.
  const locked =
    demo ||
    (pending && !(state.pendingMethod === "account.refresh" && account));
  const run = (request: AccountRequest) => {
    if (!demo) void act(request);
  };
  const web = value.portal
    ? () => run({ method: "account.portal", page: "profile" })
    : undefined;
  const { status } = value.cloud;
  const kind = planKind(value);
  const notices = [
    ...new Set(
      [
        state.error,
        value.error,
        value.notice,
        value.purchase.waiting ? null : value.purchase.message,
      ]
        // El otro equipo ya tiene su fila, con lo que se puede hacer.
        .filter(
          (message): message is string =>
            !!message && !(value.deviceLimit && message === text.elsewhere),
        )
        // El host los manda sueltos: «servicio sin conexión».
        .map((message) => message.charAt(0).toUpperCase() + message.slice(1)),
    ),
  ];
  const name =
    pilot.view?.fields.publicName.trim() ||
    account?.name ||
    value.name ||
    accountText.connected;

  const logout = (
    <Button disabled={locked} onClick={() => run({ method: "account.logout" })}>
      {value.gate === "loggingOut"
        ? accountText.loggingOut
        : accountText.logout}
    </Button>
  );
  const cooldown =
    value.deviceResetAtMs != null && value.deviceResetAtMs > Date.now()
      ? value.deviceResetAtMs
      : undefined;
  const verified = value.verified && !value.blocked;
  const devices = (
    <Apartado title={text.devicesTitle}>
      {value.deviceLimit && (
        <Fila
          bad
          title={text.elsewhere}
          detail={cooldown ? text.cooldown(cooldown) : text.elsewhereHelp}
        >
          {!cooldown && (
            <HoldButton
              variant="primary"
              disabled={disabled}
              onConfirm={() =>
                void act({ method: "account.deviceReset" }).then(() =>
                  act({ method: "account.check" }),
                )
              }
            >
              {text.useHere}
            </HoldButton>
          )}
        </Fila>
      )}
      <Fila
        title={text.thisDevice}
        detail={
          value.deviceLimit
            ? text.thisDeviceNone
            : verified
              ? text.thisDeviceUsed
              : text.thisDeviceUnchecked
        }
      >
        {logout}
      </Fila>
    </Apartado>
  );

  const connection = (label: string, connected: boolean) => (
    <Fila title={label} detail={connected ? text.connected : text.notConnected}>
      {web && (
        <Button
          disabled={locked}
          aria-label={
            connected ? text.removeName(label) : text.connectName(label)
          }
          onClick={web}
        >
          {connected ? text.remove : text.connect}
        </Button>
      )}
    </Fila>
  );
  const signIn = (account || web) && (
    <Apartado title={text.signInTitle}>
      {account ? (
        <>
          {connection(text.google, account.google)}
          {connection(text.discord, account.discord)}
          <Fila
            title={text.password}
            detail={account.password ? text.connected : text.notConnected}
          >
            {web && (
              <Button disabled={locked} onClick={web}>
                {text.changePassword}
              </Button>
            )}
          </Fila>
        </>
      ) : (
        <Fila title={text.signInOnWeb}>
          <Button disabled={locked} onClick={web}>
            {text.openWeb}
          </Button>
        </Fila>
      )}
    </Apartado>
  );
  const plan = <Plan value={value} disabled={disabled} run={run} />;
  // Un borrado a medias es lo primero que hay que resolver.
  const half = status === "incomplete";
  const removal = <Delete value={value} disabled={disabled} run={run} />;

  return (
    <Page scroll>
      <SectionChrome title={accountText.title} rail={false} />
      <Column key={pilot.sessionGeneration}>
        {notices.map((message) => (
          <Note key={message}>{message}</Note>
        ))}
        {!signedIn && <Title />}
        {!signedIn ? (
          <Apartado>
            <Fila
              title={
                value.session === "needsSignIn"
                  ? accountText.reauthenticate
                  : text.enter
              }
              detail={text.enterHelp}
            >
              <Button
                variant="primary"
                disabled={pending || !value.configured}
                onClick={() => run({ method: "account.choose" })}
              >
                {accountText.login}
              </Button>
              {value.session === "needsSignIn" && logout}
            </Fila>
          </Apartado>
        ) : (
          <>
            <Head
              name={name}
              fallbackPhoto={value.photo ?? undefined}
              plan={text.planNames[kind ?? "unknown"]}
              email={account?.email}
              disabled={locked}
              onChangeEmail={web}
            />
            {status === "loading" && !account && <Note>{text.loading}</Note>}
            {status === "failed" && (
              <Apartado>
                <Fila bad title={text.loadFailed}>
                  <Button
                    disabled={disabled}
                    onClick={() => run({ method: "account.refresh" })}
                  >
                    {text.retry}
                  </Button>
                </Fila>
              </Apartado>
            )}
            {half && removal}
            {value.deviceLimit && devices}
            {plan}
            <Pilot />
            {signIn}
            {!value.deviceLimit && devices}
            {!half && removal}
          </>
        )}
      </Column>
    </Page>
  );
}
