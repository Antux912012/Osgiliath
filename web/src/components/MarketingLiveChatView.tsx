// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import { useEffect, useMemo, useState } from 'react';
import { SEED_CAMPAIGNS, SEED_LIVE_CHAT_MESSAGES } from '../data/seedData';
import type {
  CampaignRecord,
  FeatureFlags,
  LiveChatChannel,
  LiveChatMessage,
} from '../types/osgiliath';

interface MarketingLiveChatViewProps {
  flags: FeatureFlags;
  onCreateCaseFromChat: (msg: LiveChatMessage) => void;
  onAnnounce: (msg: string) => void;
}

type ChannelFilter = 'all' | LiveChatChannel;

const CHANNEL_LABELS: Record<LiveChatChannel, string> = {
  whatsapp: 'WhatsApp',
  viber: 'Viber',
  telegram: 'Telegram',
  wechat: 'WeChat',
};

/** Nord view for Marketing Campaigns and Omnichannel Live Chat with AI CRM operations. */
export function MarketingLiveChatView({
  flags,
  onCreateCaseFromChat,
  onAnnounce,
}: MarketingLiveChatViewProps) {
  const [campaigns, setCampaigns] = useState<CampaignRecord[]>(SEED_CAMPAIGNS);
  const [newName, setNewName] = useState('');
  const [newChannel, setNewChannel] = useState<CampaignRecord['channel']>('whatsapp');
  const [newAudience, setNewAudience] = useState('250');

  const [messages, setMessages] = useState<LiveChatMessage[]>(SEED_LIVE_CHAT_MESSAGES);
  const [channelFilter, setChannelFilter] = useState<ChannelFilter>('all');
  const [selectedMsgId, setSelectedMsgId] = useState<string>(
    SEED_LIVE_CHAT_MESSAGES[0]?.id ?? ''
  );
  const [replyText, setReplyText] = useState('');
  const [aiStatus, setAiStatus] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    (async () => {
      try {
        const [cmpRes, chatRes] = await Promise.all([
          fetch('/api/v1/marketing/campaigns'),
          fetch('/api/v1/livechat/sessions'),
        ]);
        if (!active) return;

        if (cmpRes.ok) {
          const rows = (await cmpRes.json()) as CampaignRecord[];
          if (Array.isArray(rows) && rows.length > 0) setCampaigns(rows);
        }
        if (chatRes.ok) {
          const rows = (await chatRes.json()) as LiveChatMessage[];
          if (Array.isArray(rows) && rows.length > 0) setMessages(rows);
        }
      } catch {
        // Keep seed data when backend is offline.
      }
    })();
    return () => {
      active = false;
    };
  }, []);

  const filteredMessages = useMemo(() => {
    if (channelFilter === 'all') return messages;
    return messages.filter((m) => m.channel === channelFilter);
  }, [messages, channelFilter]);

  const selectedMessage = useMemo(
    () =>
      filteredMessages.find((m) => m.id === selectedMsgId) ??
      filteredMessages[0] ??
      null,
    [filteredMessages, selectedMsgId]
  );

  const handleCreateCampaign = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = newName.trim();
    if (!trimmed) return;

    const audienceSize = Math.max(1, Number.parseInt(newAudience, 10) || 100);
    const created: CampaignRecord = {
      id: `CMP-${Date.now().toString(36).toUpperCase().slice(-4)}`,
      name: trimmed,
      channel: newChannel,
      status: 'draft',
      audienceSize,
      sentCount: 0,
      openRatePct: 0,
      conversionRatePct: 0,
      updatedAt: new Date().toISOString(),
    };

    setCampaigns((prev) => [created, ...prev]);
    setNewName('');
    onAnnounce(`Created campaign ${created.name}.`);

    try {
      await fetch('/api/v1/marketing/campaigns', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(created),
      });
    } catch {
      // Saved locally when offline.
    }
  };

  const handleToggleCampaignStatus = async (cmp: CampaignRecord) => {
    const nextStatus = cmp.status === 'active' ? 'paused' : 'active';
    const nextSent =
      nextStatus === 'active' && cmp.sentCount === 0
        ? Math.round(cmp.audienceSize * 0.4)
        : cmp.sentCount;

    const updated: CampaignRecord = {
      ...cmp,
      status: nextStatus,
      sentCount: nextSent,
      updatedAt: new Date().toISOString(),
    };

    setCampaigns((prev) => prev.map((c) => (c.id === cmp.id ? updated : c)));
    onAnnounce(`${nextStatus === 'active' ? 'Launched' : 'Paused'} campaign ${cmp.name}.`);

    try {
      await fetch('/api/v1/marketing/campaigns', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(updated),
      });
    } catch {
      // Saved locally when offline.
    }
  };

  const handleSendChatReply = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = replyText.trim();
    if (!trimmed || !selectedMessage) return;

    const outbound: LiveChatMessage = {
      id: `MSG-${Date.now().toString(36).slice(-4)}`,
      sessionId: selectedMessage.sessionId,
      channel: selectedMessage.channel,
      customerName: selectedMessage.customerName,
      customerHandle: selectedMessage.customerHandle,
      text: trimmed,
      timestamp: new Date().toISOString().slice(11, 16) + ' UTC',
      direction: 'outbound',
      linkedCaseId: selectedMessage.linkedCaseId,
    };

    setMessages((prev) => [outbound, ...prev]);
    setSelectedMsgId(outbound.id);
    setReplyText('');
    onAnnounce(`Sent ${CHANNEL_LABELS[outbound.channel]} reply to ${outbound.customerName}.`);

    try {
      await fetch('/api/v1/livechat/sessions', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(outbound),
      });
    } catch {
      // Saved locally when offline.
    }
  };

  const handleAiOperation = async (
    operation: 'draft_reply' | 'create_case' | 'qualify_lead'
  ) => {
    if (!selectedMessage) return;

    if (operation === 'create_case') {
      onCreateCaseFromChat(selectedMessage);
      setAiStatus(`Created workspace case from ${selectedMessage.channel} message.`);
      return;
    }

    if (operation === 'draft_reply') {
      const draft = `Hello ${selectedMessage.customerName}, we reviewed your ${CHANNEL_LABELS[selectedMessage.channel]} message and updated your request.`;
      setReplyText(draft);
      setAiStatus('AI Assistant drafted a grounded reply.');
      onAnnounce('Inserted AI Assistant draft reply.');
    } else {
      setAiStatus(`AI Assistant tagged ${selectedMessage.customerName} as priority follow-up.`);
      onAnnounce(`Tagged ${selectedMessage.customerName} for priority CRM follow-up.`);
    }

    try {
      await fetch('/api/v1/agentic/copilot', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          operation,
          sessionId: selectedMessage.sessionId,
          channel: selectedMessage.channel,
        }),
      });
    } catch {
      // Local AI fallback already applied.
    }
  };

  return (
    <div className="infra-container">
      {flags.marketing_campaigns && (
        <section className="infra-panel" aria-label="Marketing Campaigns">
          <div className="infra-panel-head">
            <h2 className="infra-title">Marketing Campaigns</h2>
            <span className="sync-text">{campaigns.length} campaigns</span>
          </div>

          <form className="campaign-form" onSubmit={handleCreateCampaign}>
            <input
              type="text"
              className="input"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder="Campaign name"
              aria-label="Campaign name"
            />
            <select
              className="select"
              value={newChannel}
              onChange={(e) => setNewChannel(e.target.value as CampaignRecord['channel'])}
              aria-label="Campaign channel"
            >
              <option value="whatsapp">WhatsApp</option>
              <option value="email">Email</option>
              <option value="viber">Viber</option>
              <option value="telegram">Telegram</option>
              <option value="wechat">WeChat</option>
              <option value="sms">SMS</option>
            </select>
            <input
              type="number"
              min={1}
              className="input"
              value={newAudience}
              onChange={(e) => setNewAudience(e.target.value)}
              aria-label="Audience size"
            />
            <button type="submit" className="btn btn-primary" disabled={!newName.trim()}>
              Create campaign
            </button>
          </form>

          <table className="infra-table">
            <thead>
              <tr>
                <th>Campaign</th>
                <th>Channel</th>
                <th>Status</th>
                <th>Sent / Audience</th>
                <th>Open %</th>
                <th>Conv %</th>
                <th>Action</th>
              </tr>
            </thead>
            <tbody>
              {campaigns.map((cmp) => (
                <tr key={cmp.id}>
                  <td>
                    <div style={{ fontWeight: 600, color: 'var(--nord6)' }}>{cmp.name}</div>
                    <div className="mono-id">{cmp.id}</div>
                  </td>
                  <td>{cmp.channel}</td>
                  <td>
                    <span className={cmp.status === 'active' ? 'ok-text' : 'warn-text'}>
                      {cmp.status}
                    </span>
                  </td>
                  <td style={{ fontFamily: 'var(--font-mono)' }}>
                    {cmp.sentCount} / {cmp.audienceSize}
                  </td>
                  <td style={{ fontFamily: 'var(--font-mono)' }}>{cmp.openRatePct.toFixed(1)}%</td>
                  <td style={{ fontFamily: 'var(--font-mono)' }}>
                    {cmp.conversionRatePct.toFixed(1)}%
                  </td>
                  <td>
                    <button
                      type="button"
                      className="btn btn-sm"
                      onClick={() => handleToggleCampaignStatus(cmp)}
                    >
                      {cmp.status === 'active' ? 'Pause' : 'Launch'}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}

      {flags.live_chat_channels && (
        <section className="infra-panel" aria-label="Omnichannel Live Chat">
          <div className="infra-panel-head">
            <h2 className="infra-title">Omnichannel Live Chat</h2>
            <div className="segmented" role="tablist" aria-label="Live chat channel filter">
              {(
                [
                  { value: 'all', label: 'All' },
                  { value: 'whatsapp', label: 'WhatsApp' },
                  { value: 'viber', label: 'Viber' },
                  { value: 'telegram', label: 'Telegram' },
                  { value: 'wechat', label: 'WeChat' },
                ] as const
              ).map((tab) => (
                <button
                  key={tab.value}
                  type="button"
                  role="tab"
                  className="seg-btn"
                  aria-selected={channelFilter === tab.value}
                  aria-pressed={channelFilter === tab.value}
                  onClick={() => setChannelFilter(tab.value)}
                >
                  {tab.label}
                </button>
              ))}
            </div>
          </div>

          <div className="livechat-grid">
            <div className="livechat-list" role="listbox" aria-label="Customer messages">
              {filteredMessages.map((msg) => (
                <button
                  key={msg.id}
                  type="button"
                  role="option"
                  aria-selected={selectedMessage?.id === msg.id}
                  className="case-row"
                  onClick={() => setSelectedMsgId(msg.id)}
                >
                  <div className="case-row-top">
                    <span className="mono-id">
                      {CHANNEL_LABELS[msg.channel]} · {msg.direction}
                    </span>
                    <span className="sync-text">{msg.timestamp}</span>
                  </div>
                  <div className="case-subject">{msg.customerName}</div>
                  <div className="case-meta">
                    <span>{msg.text}</span>
                  </div>
                </button>
              ))}
            </div>

            <div className="livechat-detail">
              {selectedMessage ? (
                <>
                  <div className="case-row-top">
                    <div>
                      <strong style={{ color: 'var(--nord6)' }}>
                        {selectedMessage.customerName}
                      </strong>{' '}
                      <span className="mono-id">({selectedMessage.customerHandle})</span>
                    </div>
                    <span className="mono-id">
                      {CHANNEL_LABELS[selectedMessage.channel]} · {selectedMessage.sessionId}
                    </span>
                  </div>

                  <div className="hitl-reply">{selectedMessage.text}</div>

                  {flags.ai_autonomous_ops && (
                    <div className="ai-ops-bar" aria-label="AI Assistant CRM Operations">
                      <span className="section-heading" style={{ margin: 0 }}>
                        AI Assistant CRM Operations
                      </span>
                      <div className="topbar-group" style={{ flexWrap: 'wrap' }}>
                        <button
                          type="button"
                          className="btn btn-sm"
                          onClick={() => handleAiOperation('draft_reply')}
                        >
                          Draft AI Reply
                        </button>
                        <button
                          type="button"
                          className="btn btn-sm btn-primary"
                          onClick={() => handleAiOperation('create_case')}
                        >
                          Create Case in Workspace
                        </button>
                        <button
                          type="button"
                          className="btn btn-sm"
                          onClick={() => handleAiOperation('qualify_lead')}
                        >
                          Tag Priority CRM
                        </button>
                      </div>
                      {aiStatus && <p className="ok-text">{aiStatus}</p>}
                    </div>
                  )}

                  <form className="composer" style={{ padding: 0, borderTop: 'none', background: 'transparent' }} onSubmit={handleSendChatReply}>
                    <textarea
                      className="textarea"
                      value={replyText}
                      onChange={(e) => setReplyText(e.target.value)}
                      placeholder={`Reply on ${CHANNEL_LABELS[selectedMessage.channel]}...`}
                      aria-label="Live chat reply"
                    />
                    <div className="composer-actions">
                      <span className="sync-text">
                        {selectedMessage.linkedCaseId
                          ? `Linked: ${selectedMessage.linkedCaseId}`
                          : 'No linked case'}
                      </span>
                      <button
                        type="submit"
                        className="btn btn-primary"
                        disabled={!replyText.trim()}
                      >
                        Send {CHANNEL_LABELS[selectedMessage.channel]} reply
                      </button>
                    </div>
                  </form>
                </>
              ) : (
                <p className="sync-text">Select a message to reply or run CRM actions.</p>
              )}
            </div>
          </div>
        </section>
      )}
    </div>
  );
}
