// Package discover finds the endpoints dmcode can run on: the explicitly
// configured one, keyless free hosts, and local inference servers.
package discover

import (
	"fmt"
	"os"
	"time"

	"github.com/dedomorozoff/dmcode/internal/config"
	"github.com/dedomorozoff/dmcode/internal/i18n"
)

// detectProvider is the single-endpoint view of detectProviders, kept for
// callers that only need the one it will use first.
func DetectProvider() (config.Provider, error) {
	sess, err := DetectProviders()
	if err != nil {
		return config.Provider{}, err
	}
	return sess.Pool[0], nil
}

// Session is what a start-up found: the pool to run on, plus a GGUF load still
// in flight if there is one.
//
// The pending load is a separate field rather than something folded into the
// pool because it answers a different question. The pool is what the session can
// talk to *now*; a launch is a model that will exist in a minute. Handing a UI
// only the pool would tell it the model is available, and the first message of
// the session would go to a port nothing is listening on yet.
type Session struct {
	Pool    []config.Provider
	Loading *Launch
}

// keyedPreset ties an environment variable to the endpoint it selects, so a
// provider can be found with no configuration at all.
//
// The list is a named function rather than an inline literal because
// TestSetupOptionsCoverTheKeyedPresets compares it against config.SetupOptions:
// a second, hand-written copy of these endpoints would be free to drift, and the
// drift would only show up as "the wizard set up a different model than the one
// I get automatically", with nothing in the UI to explain it.
type keyedPreset struct {
	env   string
	url   string
	Model string
	API   string
	Label string
}

func keyedPresets() []keyedPreset {
	return []keyedPreset{
		{"OPENCODE_API_KEY", "https://opencode.ai/zen/v1", "big-pickle", config.APIResponses, "OpenCode Zen"},
		{"CLINE_API_KEY", "https://api.cline.bot/api/v1", "anthropic/claude-sonnet-4.6", config.APIChat, "Cline"},
		{"GROQ_API_KEY", "https://api.groq.com/openai/v1", "openai/gpt-oss-120b", config.APIResponses, "Groq"},
		// GitHub Models serves only /chat/completions — /responses answers 404.
		{"GITHUB_TOKEN", "https://models.github.ai/inference", "openai/gpt-4.1-mini", config.APIChat, "GitHub Models"},
		{"MISTRAL_API_KEY", "https://api.mistral.ai/v1", "codestral-latest", config.APIResponses, "Mistral"},
		{"OPENROUTER_API_KEY", "https://openrouter.ai/api/v1", "deepseek/deepseek-chat-v3.1:free", config.APIChat, "OpenRouter"},
		{"KILO_API_KEY", "https://api.kilo.ai/api/gateway", "kilo-auto/free", config.APIChat, "Kilo"},
		// The four below issue a working key on signup with no card attached, and
		// each was probed live before being listed: /v1/models answers, so a key
		// from the signup page is enough to reach the agent.
		{"CEREBRAS_API_KEY", "https://api.cerebras.ai/v1", "qwen-3.8-27b", config.APIChat, "Cerebras"},
		{"NVIDIA_API_KEY", "https://integrate.api.nvidia.com/v1", "z-ai/glm-5.3", config.APIChat, "NVIDIA NIM"},
		{"SAMBANOVA_API_KEY", "https://api.sambanova.ai/v1", "Meta-Llama-3.3-70B-Instruct", config.APIChat, "SambaNova"},
		{"HF_TOKEN", "https://router.huggingface.co/v1", "Qwen/Qwen3-Coder-30B-A3B-Instruct", config.APIChat, "Hugging Face"},
		// Last, because it is the only preset that bills: gen.pollinations.ai
		// meters generation in pollen, so it must not outrank a free tier
		// somebody exported. It needs a key even though its anonymous tier still
		// answers a bare completion — the host answers 401 to any body carrying
		// `tools`, `stream_options` or `reasoning_effort`, and every dmcode turn
		// carries a tools array. Probing it with no key would pass the /models
		// check and then fail every turn. The anonymous text host is the free
		// path and lives in hostedCandidates instead.
		{"POLLINATIONS_API_KEY", "https://gen.pollinations.ai/v1", "openai/gpt-5.4-nano", config.APIChat, "Pollinations"},
	}
}

// detectProviders returns the session's pool in preference order.
//
// A configured endpoint is always first and always alone: the user chose it, and
// promoting a free local server over a paid key they set up would be a
// surprise. When nothing is configured, every working free endpoint is returned
// rather than the first hit, so a host that dies mid-session has somewhere to
// go without a fresh probe.
func DetectProviders() (Session, error) {
	// A .gguf file named by DMCODE_GGUF is the most explicit configuration
	// there is — the user pointed at a specific file — so it outranks even a
	// configured endpoint. A failed launch is reported but not fatal: the
	// ordinary detection below still finds something to run on.
	//
	// It is started, not waited for. Everything that can be checked instantly is:
	// a missing .gguf or a missing llama-server is reported here, before a single
	// frame is drawn, because a user who mistyped a path learns it in
	// milliseconds instead of after the load timeout. Loading the weights is the
	// other kind of wait — tens of seconds to minutes — and that is the UI's to
	// show, not startup's to sit through.
	if os.Getenv("DMCODE_GGUF") != "" {
		if l, err := StartGGUF(); err == nil {
			return Session{Pool: []config.Provider{l.Provider()}, Loading: l}, nil
		} else {
			fmt.Fprintln(os.Stderr, "dmcode: gguf: "+err.Error())
		}
	}

	BaseURL := os.Getenv("OPENAI_BASE_URL")
	APIKey := os.Getenv("OPENAI_API_KEY")
	modelName := os.Getenv("DMCODE_MODEL")

	// An explicit endpoint always wins: the user configured it on purpose. The
	// key may legitimately be absent — keyless hosts and a local Ollama need
	// none, and requiring one would push those users to write a dummy secret
	// into .env. DMCODE_API=chat forces the /chat/completions wire for
	// endpoints that speak both, or that only speak chat.
	if BaseURL != "" {
		model := config.OrDefaultModel(modelName)
		return Session{Pool: []config.Provider{{
			BaseURL: BaseURL,
			APIKey:  APIKey,
			Model:   model,
			API:     config.EnvAPI(),
			// Ask the endpoint that enforces the limit. A configured local
			// llama-server or vLLM knows its own -c / max-model-len; guessing
			// 32k from the model name is how the first prompt fails on a 4k or
			// 16k window. Short deadline: startup must not wait long on a
			// configured endpoint that is down.
			Context: config.ModelContextTimeout(BaseURL, APIKey, model, 2*time.Second),
			Label:   i18n.T("OpenAI-compatible"),
		}}}, nil
	}

	for _, p := range keyedPresets() {
		if key := os.Getenv(p.env); key != "" {
			return Session{Pool: []config.Provider{{
				BaseURL: p.url,
				APIKey:  key,
				Model:   config.OrDefaultModel(config.FirstNonEmpty(modelName, p.Model)),
				API:     p.API,
				Label:   p.Label,
			}}}, nil
		}
	}

	// Nothing configured: look for something free that already works, so a
	// fresh checkout is usable with no setup at all.
	if pool := DiscoverFreeProviders(); len(pool) > 0 {
		return Session{Pool: pool}, nil
	}

	// Nothing answered, and a proxy is the one thing that can make every
	// endpoint look dead at once. It is named before the wizard, because the
	// wizard's whole list fails the same way and nothing in it says why — and
	// because "no free provider is configured" is a statement about providers
	// that a dead proxy makes false.
	if w := config.ProxyWarning(); w != "" {
		fmt.Fprintln(os.Stderr, "dmcode: "+w)
	}

	// Nothing found and nothing configured: ask. The wizard's own answer is the
	// provider — it is not rebuilt from the environment, because the environment
	// cannot carry two of the things it needs. A keyless option writes no
	// OPENAI_API_KEY and used to read back as "no provider configured", which is
	// the answer every free option in the list earned; and DMCODE_MODEL is
	// deliberately kept out of .env, so the chosen model came back as the qwen
	// default and was sent to whatever host the user had picked.
	p, err := config.SetupWizard()
	if err != nil {
		return Session{}, err
	}

	// A GGUF answer is a path, not an endpoint: the model id and the port are
	// decided when llama-server starts. DMCODE_GGUF was just exported by the
	// wizard, so the branch at the top of this function is re-entered rather than
	// copied — one rule for "a named .gguf outranks everything", not two.
	if p.BaseURL == "" {
		if l, gerr := StartGGUF(); gerr == nil {
			return Session{Pool: []config.Provider{l.Provider()}, Loading: l}, nil
		} else {
			fmt.Fprintln(os.Stderr, "dmcode: gguf: "+gerr.Error())
		}
		return Session{}, fmt.Errorf("no provider configured — %s", config.FreeProviderHint())
	}

	if p.BaseURL != "" {
		p.Context = config.ModelContextTimeout(p.BaseURL, p.APIKey, p.Model, 2*time.Second)
	}
	return Session{Pool: []config.Provider{p}}, nil
}
