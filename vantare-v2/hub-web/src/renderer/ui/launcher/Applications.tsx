import { type ReactNode, useId } from "react";
import type {
  AppDraft,
  AppEditor,
  CatalogApp,
  CatalogView,
  LauncherProfile,
  PickedApp,
} from "../../../contract/generated/contract";
import { profileLimits } from "../../../contract/generated/contract";
import { Glyph } from "../../assets/icons/Glyph";
import { appText as text } from "../../i18n/launcher-apps";
import { Button, IconButton } from "../Button";
import { Callout } from "../Data";
import { Input } from "../Forms";
import { Page, PageHead } from "../kit";
import { Tooltip } from "../Layers";
import {
  WindowAlertDialog as AlertDialog,
  WindowDialog as Dialog,
} from "../WindowDialog";
import { AppMark } from "./Profiles";
import "./applications.css";
import "./lanzador.css";

// Rust String::cmp compares UTF-8 bytes, independently of the machine's locale.
function compareNames(left: string, right: string) {
  const encoder = new TextEncoder();
  const a = encoder.encode(left);
  const b = encoder.encode(right);
  for (let i = 0; i < Math.min(a.length, b.length); i++) {
    if (a[i] !== b[i]) return a[i] - b[i];
  }
  return a.length - b.length;
}

export function ApplicationEditorDrawer({
  children,
  pending,
  onClose,
  returnFocus,
}: {
  children: ReactNode;
  pending: boolean;
  onClose: () => void;
  returnFocus: () => HTMLElement | false;
}) {
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Backdrop className="v-backdrop" />
        <Dialog.Popup
          className="v-launcher-app-drawer"
          aria-label={text.editor}
          aria-describedby={undefined}
          finalFocus={returnFocus}
        >
          {children}
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function ApplicationCatalog({
  value,
  profiles = [],
  query,
  pending,
  error,
  onQuery,
  onReload,
  onScan,
  onEdit,
  onFavorite,
  onRemove,
  onRetry,
  onDiscard,
}: {
  value: CatalogView;
  /** Para decir quién usa cada aplicación. */
  profiles?: LauncherProfile[];
  query: string;
  pending: boolean;
  error?: string;
  onQuery: (value: string) => void;
  onReload: () => void;
  onScan: () => void;
  onEdit: (id: string | null) => void;
  onFavorite: (app: CatalogApp) => void;
  onRemove: (app: CatalogApp) => void;
  onRetry: () => void;
  onDiscard: () => void;
}) {
  const scanHint = useId();
  const completedAt = value.lastScan
    ? new Date(value.lastScan.completedAtMs)
    : null;
  const normalized = query.trim().toLowerCase();
  const apps = value.apps
    .filter((app) =>
      [app.name, app.category].some((field) =>
        field.toLowerCase().includes(normalized),
      ),
    )
    .sort(
      (a, b) =>
        Number(b.favorite) - Number(a.favorite) || compareNames(a.name, b.name),
    );
  const present = (app: CatalogApp) => app.installed || app.found;
  // Solo importa lo que falta y algún perfil usa.
  const missing = value.apps.filter(
    (app) =>
      !present(app) &&
      profiles.some((profile) => profile.apps.includes(app.id)),
  );
  const usedBy = (id: string) =>
    profiles
      .filter((profile) => profile.apps.includes(id))
      .map((profile) => profile.name)
      .join(", ") || text.noProfile;
  return (
    <div className="v-launcher-applications v-launcher-fill">
      <Page>
        <PageHead
          title={
            missing.length
              ? text.someMissing(missing[0].name, missing.length - 1)
              : text.allFound
          }
          detail={
            <>
              {text.lastScan}{" "}
              {completedAt ? (
                <time dateTime={completedAt.toISOString()}>
                  {completedAt.toLocaleString("es-ES", {
                    year: "numeric",
                    month: "2-digit",
                    day: "2-digit",
                    hour: "2-digit",
                    minute: "2-digit",
                    hourCycle: "h23",
                  })}
                </time>
              ) : (
                text.lastScanUnknown
              )}
            </>
          }
          actions={
            <>
              <Button variant="ghost" disabled={pending} onClick={onReload}>
                {text.reload}
              </Button>
              <Tooltip
                id={pending || value.scanning ? scanHint : undefined}
                label={
                  pending || value.scanning ? text.detectionBusy : text.detect
                }
              >
                <span>
                  <Button
                    disabled={pending || value.scanning}
                    focusableWhenDisabled={pending || value.scanning}
                    aria-describedby={
                      pending || value.scanning ? scanHint : undefined
                    }
                    onClick={onScan}
                  >
                    {value.scanning ? text.detecting : text.detect}
                  </Button>
                </span>
              </Tooltip>
              <Button
                variant="strong"
                disabled={pending}
                title={text.addHelp}
                onClick={() => onEdit(null)}
              >
                {text.add}
              </Button>
            </>
          }
        />
        {error && (
          <Callout
            tone="err"
            title={error}
            actions={
              <div className="v-launcher-actions">
                <Button disabled={pending} onClick={onRetry}>
                  {text.retry}
                </Button>
                <Button disabled={pending} onClick={onDiscard}>
                  {text.discard}
                </Button>
              </div>
            }
          />
        )}
        {value.lastScan && value.lastScan.warningCount > 0 && (
          <div role="status" className="v-launcher-scan-warning">
            {text.scanWarnings(value.lastScan.warningCount)}
          </div>
        )}
        <div className="v-launcher-app-search">
          <Input
            label={text.search}
            type="search"
            placeholder={text.search}
            value={query}
            onChange={(event) => onQuery(event.currentTarget.value)}
          />
        </div>
        <section
          className="v-launcher-table"
          aria-label={text.title}
          aria-busy={pending}
        >
          <table>
            <thead>
              <tr>
                {text.columns.map((column) => (
                  <th key={column} scope="col">
                    {column}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {apps.map((app) => (
                <tr key={app.id}>
                  <td>
                    <span className="v-launcher-app-cell">
                      <AppMark
                        small
                        app={{
                          id: app.id,
                          name: app.name,
                          available: app.found,
                        }}
                      />
                      <button
                        type="button"
                        className="v-launcher-app-name"
                        disabled={pending}
                        aria-label={`${text.edit(app.name)}, ${text.method(app.category, app.steam)}`}
                        onClick={() => onEdit(app.id)}
                      >
                        <strong>{app.name}</strong>
                      </button>
                    </span>
                  </td>
                  <td>{app.category}</td>
                  <td>{app.steam ? text.steam : text.binary}</td>
                  <td>{usedBy(app.id)}</td>
                  <td
                    className="v-launcher-app-status"
                    data-found={present(app)}
                  >
                    {value.scanning
                      ? text.scanning
                      : app.installed
                        ? text.installed
                        : app.found
                          ? text.detected
                          : text.notFound}
                  </td>
                  <td>
                    <span className="v-launcher-app-actions">
                      <span
                        className="v-launcher-app-favorite"
                        data-favorite={app.favorite}
                      >
                        <IconButton
                          label={text.favorite(app.name)}
                          aria-pressed={app.favorite}
                          disabled={pending}
                          variant="ghost"
                          onClick={() => onFavorite(app)}
                        >
                          <Glyph name="star" size={15} />
                        </IconButton>
                      </span>
                      {app.removable && (
                        <IconButton
                          label={text.removeLabel(app.name)}
                          disabled={pending}
                          variant="ghost"
                          onClick={() => onRemove(app)}
                        >
                          <Glyph name="x" size={15} />
                        </IconButton>
                      )}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {!apps.length && <p className="v-muted">{text.empty}</p>}
        </section>
      </Page>
    </div>
  );
}

export function ApplicationFields({
  value,
  selected,
  pending,
  error,
  official,
  onChange,
  onPick,
  onDiscovery,
  onSave,
  onCancel,
  onRetry,
  onDiscard,
}: {
  value: AppEditor;
  selected: PickedApp | null;
  pending: boolean;
  error?: string;
  official: boolean;
  onChange: (draft: AppDraft) => void;
  onPick: () => void;
  onDiscovery: () => void;
  onSave: () => void;
  onCancel: () => void;
  onRetry: () => void;
  onDiscard: () => void;
}) {
  return (
    <div className="v-launcher-catalog v-launcher-app-editor">
      <header>
        <h2>{text.editor}</h2>
      </header>
      <div className="v-launcher-catalog-body">
        {error && (
          <Callout
            tone="err"
            title={error}
            actions={
              <div className="v-launcher-actions">
                <Button disabled={pending} onClick={onRetry}>
                  {text.retry}
                </Button>
                <Button disabled={pending} onClick={onDiscard}>
                  {text.discard}
                </Button>
              </div>
            }
          />
        )}
        <Input
          label={text.name}
          description={text.nameHelp}
          maxLength={profileLimits.name}
          value={value.draft.name}
          disabled={pending}
          onChange={(event) =>
            onChange({ ...value.draft, name: event.currentTarget.value })
          }
        />
        <p className="v-muted">
          {value.hasCustomArguments
            ? text.customArguments
            : text.defaultArguments}
        </p>
        <div className="v-launcher-executable">
          <strong>{text.executable}</strong>
          <p>{text.executableHelp}</p>
          <div className="v-launcher-actions">
            <span>
              {selected?.fileName ??
                (value.draft.useDiscovery || !value.hasExecutable
                  ? text.automatic
                  : text.configured)}
            </span>
            <Button disabled={pending} onClick={onPick}>
              {text.pick}
            </Button>
            {official && (
              <Button disabled={pending} onClick={onDiscovery}>
                {text.discovery}
              </Button>
            )}
          </div>
        </div>
        <div className="v-launcher-actions">
          <Button disabled={pending} onClick={onSave}>
            {text.save}
          </Button>
          <Button disabled={pending} onClick={onCancel}>
            {text.discard}
          </Button>
        </div>
      </div>
    </div>
  );
}
export function ApplicationRemoval({
  app,
  pending,
  onCancel,
  onConfirm,
}: {
  app: CatalogApp | null;
  pending: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <Dialog.Root
      open={app !== null}
      onOpenChange={(open) => {
        if (!open && !pending) onCancel();
      }}
    >
      <Dialog.Portal>
        <Dialog.Backdrop className="v-backdrop" />
        <Dialog.Popup className="v-launcher-removal">
          <Dialog.Title>
            {app ? text.removeMessage(app.name) : text.remove}
          </Dialog.Title>
          <Dialog.Description>{text.confirmHelp}</Dialog.Description>
          <div className="v-launcher-actions">
            <Button disabled={pending} onClick={onCancel}>
              {text.cancel}
            </Button>
            <Button variant="danger" busy={pending} onClick={onConfirm}>
              {text.remove}
            </Button>
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function ApplicationArgumentReset({
  open,
  profiles,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  profiles: number;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <AlertDialog.Root
      open={open}
      onOpenChange={(value) => {
        if (!value) onCancel();
      }}
    >
      <AlertDialog.Portal>
        <AlertDialog.Backdrop className="v-backdrop" />
        <AlertDialog.Popup className="v-dialog">
          <AlertDialog.Title>{text.argumentResetTitle}</AlertDialog.Title>
          <AlertDialog.Description>
            {text.argumentResetMessage(profiles)}
          </AlertDialog.Description>
          <div className="v-launcher-actions">
            <Button onClick={onCancel}>{text.cancel}</Button>
            <Button variant="danger" onClick={onConfirm}>
              {text.confirmArgumentReset}
            </Button>
          </div>
        </AlertDialog.Popup>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}
