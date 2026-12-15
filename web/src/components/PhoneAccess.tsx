// SPDX-License-Identifier: AGPL-3.0-only
import { useEffect, useId, useState } from "react";
import type { Client } from "../api/client";
import type { Device, LANMode, LANRequest, LANStatus, Pairing } from "../api/types";
import { dateTime } from "../lib/format";

const idleChoices: [string, string][] = [
  ["5m0s", "5 minutes"],
  ["15m0s", "15 minutes"],
  ["30m0s", "30 minutes"],
  ["1h0m0s", "1 hour"],
  ["2h0m0s", "2 hours"],
  ["8h0m0s", "8 hours"],
  ["24h0m0s", "24 hours"],
];

const modeName: Record<LANMode, string> = {
  "https-local-ca": "encrypted with DisplayLab’s local certificate",
  "https-cert": "encrypted with your certificate",
  "http-insecure": "unencrypted HTTP",
};

const offReason: Record<string, string> = {
  idle_timeout: "Phone access turned itself off after a period without use.",
  disabled_by_user: "",
  shutdown: "",
  reconfigured: "",
  listener_error: "Phone access stopped because the network listener failed. Check the address and turn it on again.",
};

interface Props {
  client: Client;
  lan: LANStatus | null;
  devices: Device[];
  onSetLAN: (req: LANRequest | { enabled: false }) => Promise<void>;
  onRevoke: (id: string) => Promise<void>;
  onClose: () => void;
}

export function PhoneAccess({ client, lan, devices, onSetLAN, onRevoke, onClose }: Props) {
  const [editing, setEditing] = useState(false);
  const enabled = lan?.enabled === true;
  return (
    <section className="phone-access" aria-labelledby="phone-title">
      <div className="panel-head">
        <h1 id="phone-title">Phone access</h1>
        <button type="button" className="quiet" onClick={onClose}>
          Close
        </button>
      </div>
      <p className="lede">
        Control measurements from a phone on the same network. DisplayLab listens only on this computer until you turn this on.
      </p>
      {lan !== null && enabled && !editing ? (
        <LANOn lan={lan} onOff={() => onSetLAN({ enabled: false })} onEdit={() => setEditing(true)} />
      ) : (
        <LANForm
          lan={lan}
          onSubmit={async (req) => {
            await onSetLAN(req);
            setEditing(false);
          }}
          onCancel={editing ? () => setEditing(false) : null}
        />
      )}
      {lan !== null && enabled && !editing && <PairingPanel client={client} lan={lan} />}
      <Devices devices={devices} onRevoke={onRevoke} />
    </section>
  );
}

function LANOn({ lan, onOff, onEdit }: { lan: LANStatus; onOff: () => Promise<void>; onEdit: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const idle = idleChoices.find(([v]) => v === lan.idleTimeout)?.[1] ?? lan.idleTimeout;
  return (
    <div className="lan-on">
      {lan.insecure && <InsecureWarning />}
      <p>
        Phone access is on at <strong className="url">{lan.url}</strong>, {lan.mode !== undefined ? modeName[lan.mode] : ""}.{" "}
        {lan.connectedClients === 1 ? "1 phone is connected." : `${lan.connectedClients.toString()} phones are connected.`} It turns
        itself off after {idle} without use.
      </p>
      <div className="form-actions">
        <button
          type="button"
          className="primary"
          disabled={busy}
          onClick={() => {
            setBusy(true);
            setError("");
            onOff()
              .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
              .finally(() => setBusy(false));
          }}
        >
          Turn off phone access
        </button>
        <button type="button" className="quiet" onClick={onEdit}>
          Change settings
        </button>
      </div>
      {error !== "" && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

function InsecureWarning() {
  return (
    <p className="insecure-warning" role="alert">
      <strong>Unencrypted connection.</strong> Anyone on this network can read the traffic, copy the phone’s access and control
      measurements. Use it only on a network you trust completely, and switch to an encrypted mode when you can.
    </p>
  );
}

function LANForm({ lan, onSubmit, onCancel }: { lan: LANStatus | null; onSubmit: (r: LANRequest) => Promise<void>; onCancel: (() => void) | null }) {
  const candidates = lan?.candidates ?? [];
  const [mode, setMode] = useState<LANMode>(lan?.mode ?? "https-local-ca");
  const [address, setAddress] = useState(lan?.address ?? candidates[0] ?? "");
  const [port, setPort] = useState(String(lan?.port ?? 8711));
  const [idle, setIdle] = useState(lan?.idleTimeout ?? "30m0s");
  const [certFile, setCertFile] = useState("");
  const [keyFile, setKeyFile] = useState("");
  const [hostname, setHostname] = useState("");
  const [ack, setAck] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const ids = { addr: useId(), port: useId(), idle: useId(), cert: useId(), key: useId(), host: useId(), ack: useId() };

  const portNum = Number(port);
  const valid =
    address !== "" &&
    Number.isInteger(portNum) &&
    portNum >= 1024 &&
    portNum <= 65535 &&
    (mode !== "https-cert" || (certFile.trim() !== "" && keyFile.trim() !== "")) &&
    (mode !== "http-insecure" || ack);

  async function submit() {
    if (!valid) return;
    setBusy(true);
    setError("");
    const req: LANRequest = { enabled: true, mode, address, port: portNum, acknowledgeInsecure: mode === "http-insecure" && ack, idleTimeout: idle };
    if (mode === "https-cert") {
      req.certFile = certFile.trim();
      req.keyFile = keyFile.trim();
      if (hostname.trim() !== "") req.hostname = hostname.trim();
    }
    try {
      await onSubmit(req);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  const reasonText = lan?.disabledReason !== undefined ? (offReason[lan.disabledReason] ?? "") : "";

  return (
    <form className="lan-form" onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}>
      {reasonText !== "" && <p className="state-reason attention">{reasonText}</p>}
      <fieldset>
        <legend>Connection</legend>
        <label className="choice">
          <input type="radio" name="mode" checked={mode === "https-local-ca"} onChange={() => setMode("https-local-ca")} />
          <span>
            <strong>Encrypted with a local certificate</strong> (recommended)
            <span className="help">DisplayLab makes a certificate authority that is valid only for this network. You install it on the phone once.</span>
          </span>
        </label>
        <label className="choice">
          <input type="radio" name="mode" checked={mode === "https-cert"} onChange={() => setMode("https-cert")} />
          <span>
            <strong>Encrypted with your own certificate</strong>
            <span className="help">For a domain you control. Give the PEM certificate and key files on this computer.</span>
          </span>
        </label>
        <label className="choice">
          <input type="radio" name="mode" checked={mode === "http-insecure"} onChange={() => setMode("http-insecure")} />
          <span>
            <strong>Unencrypted HTTP</strong> (insecure compatibility mode)
            <span className="help">Only for phones that cannot use the encrypted modes.</span>
          </span>
        </label>
      </fieldset>

      {mode === "https-cert" && (
        <div className="field-row">
          <div>
            <label htmlFor={ids.cert}>Certificate file</label>
            <input id={ids.cert} value={certFile} placeholder="/path/to/fullchain.pem" onChange={(e) => setCertFile(e.target.value)} />
          </div>
          <div>
            <label htmlFor={ids.key}>Key file</label>
            <input id={ids.key} value={keyFile} placeholder="/path/to/privkey.pem" onChange={(e) => setKeyFile(e.target.value)} />
          </div>
          <div>
            <label htmlFor={ids.host}>Name for phones (optional)</label>
            <input
              id={ids.host}
              value={hostname}
              placeholder="displaylab.example.com"
              aria-describedby={`${ids.host}-help`}
              onChange={(e) => setHostname(e.target.value)}
            />
            <span id={`${ids.host}-help`} className="help">
              Needed for a wildcard certificate. The name must point to this computer on your network.
            </span>
          </div>
        </div>
      )}
      {mode === "http-insecure" && (
        <>
          <InsecureWarning />
          <label className="choice" htmlFor={ids.ack}>
            <input id={ids.ack} type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} />
            <span>I understand that this connection is not encrypted.</span>
          </label>
        </>
      )}

      <div className="field-row">
        <div>
          {candidates.length > 0 ? (
            <label htmlFor={ids.addr}>Network address</label>
          ) : (
            <span className="field-label">Network address</span>
          )}
          {candidates.length > 0 ? (
            <select id={ids.addr} value={address} onChange={(e) => setAddress(e.target.value)}>
              {candidates.map((c) => (
                <option key={c} value={c}>
                  {c}
                </option>
              ))}
            </select>
          ) : (
            <p className="field-error">
              No private network address found. Connect this computer to your home network and reopen this panel.
            </p>
          )}
        </div>
        <div>
          <label htmlFor={ids.port}>Port</label>
          <input id={ids.port} inputMode="numeric" value={port} aria-invalid={!(portNum >= 1024 && portNum <= 65535)} onChange={(e) => setPort(e.target.value)} />
        </div>
        <div>
          <label htmlFor={ids.idle}>Turn off after</label>
          <select id={ids.idle} value={idle} onChange={(e) => setIdle(e.target.value)}>
            {idleChoices.map(([v, label]) => (
              <option key={v} value={v}>
                {label} without use
              </option>
            ))}
          </select>
        </div>
      </div>

      {error !== "" && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <div className="form-actions">
        <button type="submit" className="primary" disabled={busy || !valid}>
          Turn on phone access
        </button>
        {onCancel !== null && (
          <button type="button" className="quiet" onClick={onCancel}>
            Cancel
          </button>
        )}
      </div>
    </form>
  );
}

function useCountdown(until: string | null): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (until === null) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [until]);
  return until === null ? 0 : Math.max(0, Math.round((new Date(until).getTime() - now) / 1000));
}

function PairingPanel({ client, lan }: { client: Client; lan: LANStatus }) {
  const [pairing, setPairing] = useState<Pairing | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const left = useCountdown(pairing?.expiresAt ?? null);

  async function create() {
    setBusy(true);
    setError("");
    try {
      setPairing(await client.createPairing());
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  const expired = pairing !== null && left === 0;
  return (
    <section className="pairing" aria-labelledby="pair-title">
      <h2 id="pair-title">Pair a phone</h2>
      {pairing === null || expired ? (
        <>
          {expired && <p className="state-reason">The pairing code expired. Make a new one.</p>}
          <button type="button" className="primary" disabled={busy} onClick={() => void create()}>
            Show pairing code
          </button>
        </>
      ) : (
        <ol className="pair-steps">
          {pairing.caQrSvg !== undefined && (
            <li>
              <h3>Install DisplayLab’s certificate on the phone</h3>
              <img className="qr" src={pairing.caQrSvg} alt={`QR code for ${pairing.caUrl ?? "the certificate"}`} width={168} height={168} />
              <p>
                Scan with the phone’s camera. Safari warns that the connection is not private: this is expected until the certificate is
                installed. Continue, allow the download, then install the profile in Settings under General, VPN & Device Management, and
                turn on full trust under General, About, Certificate Trust Settings.
              </p>
              <p className="fingerprint">
                Before trusting it, check that the certificate’s SHA-256 fingerprint is <code>{pairing.caFingerprint}</code>
              </p>
            </li>
          )}
          <li>
            <h3>Pair</h3>
            <img className="qr" src={pairing.qrSvg} alt={`QR code for ${pairing.url}`} width={168} height={168} />
            <p>
              Scan with the phone and confirm. The code works once and expires in{" "}
              <span className="num">
                {Math.floor(left / 60)}:{String(left % 60).padStart(2, "0")}
              </span>
              .
            </p>
            {lan.insecure && <p className="state-reason attention">This phone will connect without encryption.</p>}
          </li>
        </ol>
      )}
      {error !== "" && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
    </section>
  );
}

function Devices({ devices, onRevoke }: { devices: Device[]; onRevoke: (id: string) => Promise<void> }) {
  const [confirm, setConfirm] = useState<string | null>(null);
  const [error, setError] = useState("");
  const active = devices.filter((d) => d.revokedAt === null);
  return (
    <section className="devices" aria-labelledby="devices-title">
      <h2 id="devices-title">Paired phones</h2>
      {active.length === 0 ? (
        <p className="muted">No phones are paired.</p>
      ) : (
        <ul>
          {active.map((d) => (
            <li key={d.id}>
              <span className="device-name">{d.name}</span>
              <span className="muted">
                Paired {dateTime(d.createdAt)}
                {d.lastSeenAt !== null ? `, last seen ${dateTime(d.lastSeenAt)}` : ""}
              </span>
              <button
                type="button"
                className={confirm === d.id ? "danger" : "quiet"}
                onClick={() => {
                  if (confirm !== d.id) {
                    setConfirm(d.id);
                    return;
                  }
                  setError("");
                  onRevoke(d.id)
                    .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
                    .finally(() => setConfirm(null));
                }}
              >
                {confirm === d.id ? "Confirm removal" : "Remove"}
              </button>
            </li>
          ))}
        </ul>
      )}
      {error !== "" && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
    </section>
  );
}
