---
title: AnyDask — Registro de Decisões de Arquitetura (ADR)
status: ativo
updated: 2026-11-26
tags:
  - adr
  - decisions
  - architecture
---

# Registro de Decisões de Arquitetura (ADRs)

Voltar para [[00-INDEX]] | Ver arquitetura em [[01-ARCHITECTURE]]

---

## ADR-001: Transporte via WebRTC P2P (`pion/webrtc`) sobre Tailscale Mesh VPN

- **Data:** 2026-11-26
- **Status:** Proposto (Aguardando aprovação)

### Contexto
Precisamos conectar um smartphone Android a um Mac Mini (macOS) e um PC (Windows 11) em redes diferentes (Wi-Fi / 4G / 5G) com latência `< 50ms`, sem expor portas na internet pública e dentro de um prazo de 1 mês.

### Decisão
Utilizar **Tailscale (WireGuard)** como camada de túnel seguro privado entre Android, Mac Mini e Windows 11, executando **WebRTC direto (P2P)** com signaling WebSocket embarcado no próprio Host Agent.

### Alternativas Avaliadas e Rejeitadas
1. **Wrapper sobre Sunshine + Moonlight:** Excelente performance em Windows/NVIDIA, mas o suporte do Sunshine ao macOS (captura + injeção de input) é historicamente instável; além disso, o protocolo GameStream não oferece DataChannels flexíveis para sincronizar o Agente de IA, Kill Switch, áudio do Orb e overlays de coordenadas em uma única sessão coesa.
2. **Fork do RustDesk:** Código-fonte grande e acoplado a infraestrutura própria de relay/ID server; customizar UI Apple Glass + Computer Use profundo consumiria mais tempo entendendo o legado do que construindo um core enxuto focado no nosso caso de uso.
3. **VNC / RDP / WebSocket com JPEG:** Latência e banda inaceitáveis para uso fluído (não usa hardware H.264 stateful nem transporte UDP sem head-of-line blocking).
4. **WebRTC com servidor STUN/TURN próprio na nuvem:** Exige provisionar, pagar e proteger servidor público (coturn + auth server), aumentando complexidade de infraestrutura no MVP de 1 mês.

### Consequências
- **Positivas:** Zero portas abertas; criptografia dupla (WireGuard + DTLS-SRTP); conexão WebRTC fecha instantaneamente via `ICE host candidates`; funciona em CGNAT/4G/5G sem manter servidor TURN.
- **Trade-off:** Exige o app Tailscale ativo no Android, Mac Mini e Windows 11 (setup único de 2 minutos). No futuro (Fase 2), pode-se adicionar signaling/TURN opcional sem mudar o protocolo WebRTC.

---

## ADR-002: Host Agent Unificado em Go com Bridges Nativos (macOS & Windows)

- **Data:** 2026-11-26
- **Status:** Proposto (Aguardando aprovação)

### Contexto
O Host Agent precisa rodar com baixo uso de CPU/RAM em macOS e Windows 11, fazer streaming WebRTC H.264 acelerado por hardware, injetar eventos de mouse/teclado nativos e executar o Orquestrador de IA.

### Decisão
Construir o Host Agent em **Go**, utilizando **`pion/webrtc`**, com pacotes isolados por plataforma (`build tags` `darwin` e `windows`) para captura de tela GPU/H.264 e injeção de input nativa (`CGEventPost` no macOS e `SendInput` no Windows). Na Semana 1, usar uma abstração `ScreenCapturer` que permita subir vídeo H.264 imediatamente e plugar o backend nativo (`ScreenCaptureKit + VideoToolbox` / `DXGI + MediaFoundation`) sem alterar o restante do pipeline.

### Alternativas Avaliadas e Rejeitadas
1. **Rust puro:** Performance excelente, mas o ecossistema cross-platform de WebRTC + VideoToolbox + DXGI/NVENC exige muito código `unsafe`/FFI e tempo de compilação/debug que coloca em risco o prazo de 1 mês.
2. **Python:** Excelente para IA, mas péssimo para streaming de vídeo 60fps de baixa latência (GIL, overhead de memória, `aiortc` significativamente mais lento que `pion/webrtc` e difícil de empacotar como serviço leve).
3. **Node.js / Electron:** Alto consumo de RAM em segundo plano e falta de acesso nativo direto de baixa latência a DXGI/ScreenCaptureKit/CGEvent sem múltiplos módulos nativos C++ frágeis.

### Consequências
- **Positivas:** Binário único e leve; `pion/webrtc` é maduro e battle-tested; goroutines simplificam drasticamente o pipeline concorrente (Video + InputArbiter + AI Orchestrator + Kill Switch com `context.WithCancel`).
- **Trade-off:** Requer pequenas bridges em Objective-C/Swift (CGo) no macOS para `ScreenCaptureKit`/`VideoToolbox` e syscalls Win32/COM no Windows para `DXGI`.

---

## ADR-003: Cliente Android Nativo em Kotlin + Jetpack Compose

- **Data:** 2026-11-26
- **Status:** Proposto (Aguardando aprovação)

### Contexto
O app mobile será usado exclusivamente em smartphone Android, exigindo decodificação de vídeo H.264 por hardware com mínima latência, captura de gestos de alta frequência (trackpad/toque) e interface inspirada na Apple com **Glassmorphism e blur em tempo real** sobre o stream de vídeo.

### Decisão
Desenvolver nativamente em **Kotlin + Jetpack Compose**, usando `libwebrtc` (`io.getstream:stream-webrtc-android`), renderização em `TextureView` (para permitir blur real do conteúdo do stream por trás dos painéis de vidro) e **Haze / RenderEffect (AGSL)** para Glassmorphism fluido a 60/120fps.

### Alternativas Avaliadas e Rejeitadas
1. **Flutter:** `SurfaceView`/PlatformViews de WebRTC têm restrições sérias com `BackdropFilter` (blur em tempo real sobre vídeo nativo frequentemente falha ou causa quedas severas de FPS no Android).
2. **React Native:** Bridge adiciona jitter em gestos de trackpad de 120Hz e o suporte a `RenderEffect`/AGSL shaders customizados (efeito líquido do Orb estilo Siri) é muito inferior ao Compose nativo.

### Consequências
- **Positivas:** Estética Apple Glass de altíssimo nível sobre vídeo ao vivo; acesso direto ao `MediaCodec`, `AudioRecord` e `Android Keystore`; zero overhead de abstração multiplataforma desnecessária.
- **Trade-off:** Código mobile exclusivo para Android (se futuramente houver cliente iOS, será construído em SwiftUI reaproveitando 100% do Host Agent e do protocolo).

---

## ADR-004: Orquestrador de Computer Use Embarcado no Host Agent

- **Data:** 2026-11-26
- **Status:** Proposto (Aguardando aprovação)

### Contexto
O Agente de IA precisa capturar frames da tela, inspecionar a janela ativa/acessibilidade, chamar APIs de LLM (Claude/Gemini/OpenAI) e executar cliques, digitação e comandos shell em loop rápido.

### Decisão
Executar o **Orquestrador de IA diretamente no Host Agent** (macOS / Windows), recebendo o comando inicial e as credenciais de sessão pelo DataChannel `control` vindo do Android.

### Alternativas Avaliadas e Rejeitadas
1. **Orquestrador rodando no Android:** Obrigado a capturar frames já comprimidos pelo vídeo (menor nitidez de texto pequeno para OCR/visão), enviar via 4G/5G para a LLM e enviar cada clique de volta pela rede — dobrando a latência de cada passo e consumindo muito pacote de dados móvel.
2. **Servidor Cloud Intermediário:** Adiciona custo mensal, ponto único de falha, preocupação de privacidade (screenshots da tela pessoal passando por um backend extra) e mais código para manter no prazo de 1 mês.

### Consequências
- **Positivas:** Screenshots nítidos retirados direto do framebuffer local antes da compressão agressiva de vídeo; execução direta de shell + árvore de acessibilidade; Kill Switch determinístico no mesmo processo do `InputArbiter`.
- **Trade-off:** O Host precisa de acesso à internet para chamar as APIs das LLMs (o que já é garantido pois está conectado ao Android).

---

## ADR-005: Arquitetura Model-Agnostic (Strategy/Adapter) + BYOK

- **Data:** 2026-11-26
- **Status:** Proposto (Aguardando aprovação)

### Contexto
Modelos de Computer Use evoluem rapidamente e variam em custo/velocidade (ex: Gemini Flash para tarefas rápidas + áudio nativo, Claude Sonnet para raciocínio visual complexo de código/UI, OpenRouter para flexibilidade).

### Decisão
Isolar todos os provedores atrás de uma interface `LLMProvider` com esquema de ações canônico (`mouse_move`, `click`, `double_click`, `drag`, `type`, `hotkey`, `scroll`, `shell`, `wait`, `done`) e `CoordinateMapper` agnóstico a resolução. Suportar nativamente **Anthropic**, **Google Gemini** e **OpenAI/OpenRouter** com troca em tempo real na tela de Configurações do Android.

### Consequências
- **Positivas:** Sem vendor lock-in; permite usar perfis diferentes (ex: *"Rápido/Barato"* vs *"Precisão Máxima"*) direto no overlay do Orb.
- **Trade-off:** Cada adapter precisa traduzir pequenas diferenças de formato de coordenadas (pixels escalados no Claude vs escala `0..1000` no Gemini).

---

## ADR-006: Segurança Operacional, `InputArbiter` e Guardrails do Agente

- **Data:** 2026-11-26
- **Status:** Proposto (Aguardando aprovação)

### Contexto
Um agente com controle real de mouse, teclado e terminal pode causar danos se interpretar mal uma instrução ou alucinar um clique.

### Decisão
1. **Kill Switch de Prioridade Máxima:** Botão sempre visível no Android enquanto o agente age; cancela o `context.Context`, bloqueia injeção de input no `InputArbiter` em `< 10ms` e mata processos shell iniciados pela tarefa.
2. **Acesso Fail-Closed:** Perda de conexão WebRTC (> 3s) aborta o agente automaticamente.
3. **Guardrails Configuráveis:** Comandos shell potencialmente destrutivos (`rm -rf`, `sudo`, `format`, `git push --force`, etc.) ou áreas sensíveis exigem confirmação em 1 toque no Android antes da execução (com opção de desativar por sessão se o usuário desejar autonomia total).
4. **Pairing Autenticado:** Host só aceita conexões assinadas com token/chave pareada via QR Code no primeiro setup.

### Consequências
- **Positivas:** Uso seguro em máquinas pessoais de produção (Mac Mini e PC Windows 11).
- **Trade-off:** Pequena etapa de pairing inicial (feita uma única vez por máquina).

---

## ADR-007: Estratégia Dual-Track Mobile — PWA Fullscreen Apple Glass Embarcado Antes do APK Nativo

- **Data:** 2026-11-26
- **Status:** Aprovado

### Contexto
O ambiente atual de desenvolvimento no Windows 11 não possui Android Studio/JDK/Android SDK instalados ainda, e o usuário deseja ter o sistema completo funcionando no smartphone Android o mais rápido possível, sem abrir mão de `< 50ms` de latência nem da estética Apple Glass.

### Decisão
Entregar primeiro um **Cliente Mobile PWA Fullscreen Apple Glass** servido diretamente pelo próprio Host Agent (`//go:embed`), utilizando o engine WebRTC nativo do Chrome Android (`libwebrtc` + decode H.264 por hardware `MediaCodec`) e `backdrop-filter: blur(28px)` acelerado por GPU. Mantemos o mesmo protocolo binário/JSON de WebRTC para plugar o cliente **Kotlin + Jetpack Compose** (APK nativo, ADR-003) na sequência sem reescrever o backend.

### Consequências
- **Positivas:** Uso real no Android no Dia 1 via QR Code / "Adicionar à Tela Inicial" (fullscreen sem barra de URL); zero fricção de build APK inicial; Glassmorphism real sobre `<video>` com 60/120fps; suporta também abertura instantânea em qualquer dispositivo (Android, iPad, outro notebook).
- **Trade-off:** Armazenamento de API Keys fica em `localStorage`/IndexedDB criptografado na sessão do navegador até a chegada do APK nativo com Android Keystore.

---

## ADR-008: Computer Use Híbrido — Acessibilidade Primeiro + Visão sob Demanda + Action Batching

- **Data:** 2026-12-06
- **Status:** Aprovado e Implementado

### Contexto
Enviar um screenshot `1280px` em todos os passos do agente de Computer Use consome ~3.000–4.000 tokens de entrada por turno (e frequentemente exige 3–5 turnos para tarefas simples como trocar de aba e despausar um vídeo), elevando o custo e a latência total, além de ainda sujeitar cliques pequenos (abas, botões estreitos) a erros de estimativa de pixel.

### Decisão
Adotar uma arquitetura **Híbrida (Acessibilidade Primeiro + Visão sob Demanda)** como padrão (`Modo Econômico`, configurável no celular):
1. **Extração Nativa de UI em BFS:** No Windows 11, um worker persistente C# (`UIAutomationClient`, pré-aquecido no boot do Host) percorre a janela ativa em largura (BFS, limite 480ms) extraindo abas, botões, campos e links com coordenadas exatas; no macOS, o `AXUIElement` em CGo realiza o mesmo BFS in-process (`~10–25ms`).
2. **Modo Texto/Acessibilidade + Ferramentas Dinâmicas:** Quando há >= 3 elementos interativos e o pedido não exige leitura visual explícita, o turno é enviado **sem screenshot** (`~1.216` tokens vs `~2.730–4.067` com imagem), expondo `click_element(id)` (precisão de pixel 100%) e omitindo cliques cegos por coordenada.
3. **Visão sob Demanda & Fallback Automático:** O screenshot só é capturado quando: (a) o usuário desativa o Modo Econômico, (b) o pedido pede inspeção visual explícita ("explica o que está na tela", "erro visível"), (c) a janela expõe `< 3` elementos (canvas/jogos/vídeo fullscreen), (d) a ação anterior falhou ou repetiu, ou (e) o próprio modelo chama `request_screenshot`.
4. **Action Batching (`run_sequence`):** Permite executar de 2 a 4 sub-ações óbvias num único turno (ex: clicar aba YouTube -> aguardar -> `hotkey ["k"]`), checando o Kill Switch (`< 10ms`) e os Guardrails antes de cada sub-ação.
5. **Modelo Primário Validado por Benchmark:** Manter `gemini-3-flash-preview` com `thinkingLevel: "low"` como primário em todos os turnos (`~1.1–1.4s` estáveis e excelente uso de `run_sequence`), usando `gemini-3.1-flash-lite` (também com `thinkingLevel: "low"`) apenas como fallback de resiliência após benchmarks ao vivo mostrarem 503/latência 3–12s no lite.

### Consequências
- **Positivas:** Redução medida de **~70% a ~89%** no total de tokens por tarefa (ex: trocar de aba + despausar YouTube em 1 turno de `1,3s` e `~1.295` tokens totais sem screenshot), cliques determinísticos sem errar alvo, e recuperação visual imediata quando necessário.
- **Trade-off:** Em apps que não expõem controles à árvore de acessibilidade (jogos/canvas), o fallback automático aciona a visão diretamente no mesmo passo sem perder turnos.

---

## ADR-009: Cofre Nativo Unificado no Android, Happy Eyeballs (LAN + Tailscale) e Reconexão Silenciosa (`v1.0.7`)

- **Data:** 2026-12-06
- **Status:** Aprovado e Implementado

### Contexto
Como o WebView do Android isola `localStorage` por origem (`http://IP:8787`), ao alternar entre o PC (`100.116.123.106`) e o Mac Mini (`100.66.145.22`), o host salvo em uma origem desaparecia ao abrir a outra. Além disso, trocas de rede (Wi-Fi <-> 4G/5G) ou bloqueio de tela do celular exigiam reconexão manual, e o PC/Mac precisavam ser mantidos acordados e iniciados manualmente.

### Decisão
1. **Cofre Único Nativo no Android (`MainActivity.kt` `SharedPreferences`):** Armazenar `saved_hosts_json`, `saved_settings_json` e `last_host_json` nativamente no Android como fonte única de verdade, exposta ao `app.js` via `AnyDaskNative` (`getSavedHostsJson`/`saveHostsJson`/`getSettingsJson`/`saveSettingsJson`) e espelhada no Host via `/api/peers` (`~/.anydask/peers.json`).
2. **Múltiplos Endpoints + Happy Eyeballs:** Cada host anuncia todas as suas URLs reais (LAN + Tailscale) em `host.info.endpoints` e `/api/health`. Ao conectar (no boot nativo e no JS), o app testa todos os endpoints em paralelo (`1,8s`) e escolhe automaticamente o mais rápido (LAN em casa, Tailscale no 4G/5G).
3. **Reconexão Silenciosa + `onResume`:** Ao desbloquear o celular (`MainActivity.onResume` -> `window.__onAppResume`) ou sofrer micro-quedas de rede, o app faz um probe rápido (`850ms`) e reconecta silenciosamente em até 6 tentativas com backoff rápido mantendo o último frame sob uma pílula discreta (`#reconnectPill`) sem interromper o usuário nem degradar o P2P direto.
4. **Host Sempre Vivo:** Anti-sleep nativo no próprio binário (`SetThreadExecutionState` no Windows 11; `caffeinate -i -s -w <pid>` no macOS — desativável com `--allow-sleep`) + instaladores de Auto-Start na sessão interativa (`install-autostart-win.ps1` e `install-autostart-mac.sh`).

### Consequências
- **Positivas:** Zero perda de hosts ou API Keys entre máquinas/redes; alternância transparente entre LAN e Tailscale; reconexão quase imperceptível após sleep/troca de rede mantendo 100% da latência P2P (`~10ms @ 60fps`).
- **Trade-off:** Exige instalar o APK `v1.0.7` uma vez no celular para ativar o cofre nativo e o gancho `onResume`.



