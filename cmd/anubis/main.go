package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"anubis/internal/agent"
	"anubis/internal/balance"
	"anubis/internal/bench"
	"anubis/internal/embaumement"
	"anubis/internal/engine"
	"anubis/internal/passeur"
	"anubis/internal/presets"
	"anubis/internal/providers"
	"anubis/internal/reclaimer"
	"anubis/internal/server"
	"anubis/internal/telemetry"
	"sillage"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	sub := os.Args[1]
	switch sub {
	case "serve":
		runServe(os.Args[2:])
	case "preheat":
		runPreheat(os.Args[2:])
	case "reclaim":
		runReclaim(os.Args[2:])
	case "bench":
		runBench(os.Args[2:])
	case "convert":
		runConvert(os.Args[2:])
	case "watchdog":
		runWatchdog(os.Args[2:])
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Sous-commande inconnue: %q\n\n", sub)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Anubis — Moteur d'inférence hybride CPU/GPU à faible VRAM
Usage:
  anubis serve   [flags]   Démarre le serveur HTTP OpenAI-compat + UI + télémétrie
  anubis preheat [flags]   Préchauffe un profil d'experts MoE sur un serveur actif
  anubis reclaim [flags]   Libère la RAM (Working Set / EcoQoS) et affiche le bilan
  anubis bench   [flags]   Exécute la suite de non-régression (10 prompts étalons)
  anubis convert [flags]   Convertit un .gguf vers le format aligné 4096o ANUBIS01`)
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "Adresse d'écoute HTTP")
	modelPath := fs.String("model", "", "Chemin vers le modèle .gguf")
	dllPath := fs.String("dll", "", "Chemin explicite vers anubis_core.dll")
	llamaDLL := fs.String("llama-dll", "llama.dll", "Chemin vers llama.dll (inférence GGUF réelle)")
	llamaServer := fs.String("llama-server", "", "Chemin vers llama-server.exe (active draft-mtp + ngram-mod 30+ tok/s)")
	nGPULayers := fs.Int("n-gpu-layers", -1, "Couches GPU (-1 = mode -cmoe : 100% couches denses GPU + experts MoE CPU)")
	ctxSize := fs.Uint("ctx", 12288, "Taille de la fenêtre de contexte (tokens)")
	useCUDA := fs.Bool("use-cuda", true, "Activer le Driver CUDA réel (nvcuda.dll) pour le double buffering DMA")
	directIO := fs.Bool("direct-io", false, "Activer FILE_FLAG_NO_BUFFERING (I/O direct NVMe pour gros GGUF)")
	dataDir := fs.String("data-dir", ".anubis_data", "Répertoire des archives ANUBIS01 et snapshots *.kvbin")
	logFile := fs.String("log-file", "", "Fichier de logs lisible (par défaut <data-dir>/anubis.log)")
	agentDir := fs.String("agent-dir", ".", "Répertoire de travail autorisé pour le Mode Agent")
	agentAllowExec := fs.Bool("agent-allow-exec", true, "Autoriser l'outil run_command en Mode Agent")
	vramMB := fs.Uint("vram-budget-mb", 1400, "Budget VRAM pour les experts MoE (Mo)")
	cpuThreads := fs.Uint("threads", 7, "Nombre de threads CPU AVX2 en décodage")
	autoCal := fs.Bool("auto-calibrate", true, "Auto-calibration matériel + GGUF au démarrage")

	// Feature Flags (Section 15.5)
	mvp := fs.Bool("mvp", false, "Mode MVP strict (V0.1)")
	enableReclaimer := fs.Bool("enable-reclaimer", false, "Active le Memory Reclaimer au démarrage")
	enablePreheat := fs.Bool("enable-preheat", true, "Active le préchauffage déterministe")
	enablePresets := fs.Bool("enable-presets", true, "Active les Calibration Presets")
	enableUI := fs.Bool("enable-ui", true, "Active l'UI statique embarquée (/ui)")

	expLookup := fs.Bool("exp-prompt-lookup", false, "Exp 12.1: Prompt Lookup Decoding")
	expMarkov := fs.Bool("exp-markov", false, "Exp 12.3: Prédiction Markov inter-couches")
	expCoW := fs.Bool("exp-cow-branching", false, "Exp 12.2: Copy-on-Write KV/GDN")
	expBitSlice := fs.Bool("exp-bit-slicing", false, "Exp 12.4: Bit-Slicing par entropie")
	expDecayKV := fs.Bool("exp-decaying-kv", false, "Exp 12.5: Decaying Precision KV")
	expIdleCal := fs.Bool("exp-idle-calibration", false, "Exp 12.6: Idle Shadow Calibration")
	_ = fs.Parse(args)

	flags := engine.FeatureFlags{
		MVPMode:            *mvp,
		EnableReclaimer:    *enableReclaimer,
		EnablePreheat:      *enablePreheat,
		EnablePresets:      *enablePresets,
		EnableUI:           *enableUI,
		ExpPromptLookup:    *expLookup,
		ExpMarkov:          *expMarkov,
		ExpCoWBranching:    *expCoW,
		ExpBitSlicing:      *expBitSlice,
		ExpDecayingKV:      *expDecayKV,
		ExpIdleCalibration: *expIdleCal,
	}

	// Journalisation lisible (console + fichier + /v1/logs)
	resolvedLog := *logFile
	if resolvedLog == "" {
		resolvedLog = filepath.Join(*dataDir, "anubis.log")
	}
	logHub, err := telemetry.NewLogHub(resolvedLog, 250)
	if err == nil {
		log.SetOutput(logHub)
		defer logHub.Close()
	}

	// Graceful shutdown & panic recovery (Section 13.5)
	rec := reclaimer.New(reclaimer.DefaultConfig())
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[ANUBIS][PANIC] récupération d'urgence: %v", r)
			rec.Restore()
			os.Exit(2)
		}
	}()

	tel := telemetry.NewCollector()
	if flags.EnableReclaimer {
		rep := rec.Reclaim()
		log.Printf("[Reclaimer] %s | libéré: %.1f Mo | dispo: %.1f Mo | %s",
			rep.Status, rep.ReclaimedMB, rep.AfterAvailMB, rep.Duration.Round(time.Millisecond))
		tel.Update(func(s *engine.TelemetrySnapshot) {
			s.RAMReclaimedMB = rep.ReclaimedMB
			s.ReclaimerStatus = rep.Status
		})
		stateFile := filepath.Join(*dataDir, "reclaim_pids.json")
		if err := rec.SaveStateFile(stateFile); err == nil {
			if exe, eErr := os.Executable(); eErr == nil {
				wdCmd := exec.Command(exe, "watchdog", "--parent-pid", fmt.Sprintf("%d", os.Getpid()), "--state-file", stateFile)
				if wdErr := wdCmd.Start(); wdErr == nil {
					defer func() {
						if wdCmd.Process != nil {
							_ = wdCmd.Process.Kill()
						}
						_ = os.Remove(stateFile)
					}()
				}
			}
		}
	}
	defer rec.Restore()

	archiveDir := filepath.Join(*dataDir, "archives")
	kvDir := filepath.Join(*dataDir, "kvbin")

	archStore, err := balance.NewArchiveStore(archiveDir)
	if err != nil {
		log.Fatalf("Erreur init ArchiveStore: %v", err)
	}
	kvStore, err := embaumement.NewStore(kvDir)
	if err != nil {
		log.Fatalf("Erreur init Embaumement: %v", err)
	}

	tok := balance.NewTokenizer()
	comp := balance.NewCompactor(tok, archStore)
	defer comp.Close()

	deferLocalLoad := false
	if provMgr := providers.NewManager(filepath.Join(*dataDir, "providers.json")); provMgr != nil {
		if extProv, hasExt := provMgr.Active(); hasExt {
			deferLocalLoad = true
			log.Printf("[Boot] API externe '%s' (%s) active par défaut — chargement du modèle local différé", extProv.Name, extProv.Model)
		}
	}

	if *autoCal && *modelPath != "" && !deferLocalLoad {
		explicit := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
		snap := tel.Snapshot()
		cal := passeur.ComputeAutoCalibration(*modelPath, snap.VRAMTotalMB, snap.VRAMUsedMB)
		if !explicit["threads"] {
			*cpuThreads = uint(cal.RecommendedThreads)
		}
		if !explicit["ctx"] {
			*ctxSize = uint(cal.RecommendedCtx)
		}
		if !explicit["vram-budget-mb"] {
			*vramMB = uint(cal.RecommendedVRAMMB)
		}
		if !explicit["n-gpu-layers"] && cal.NumExperts == 0 && cal.RecommendedGPULay >= 0 {
			*nGPULayers = int(cal.RecommendedGPULay)
		}
		log.Printf("[AutoCalibrate] %s", cal.Summary)
	}

	pas, err := passeur.New(passeur.Config{
		ModelPath:       *modelPath,
		DLLPath:         *dllPath,
		LlamaDLLPath:    *llamaDLL,
		LlamaServerPath: *llamaServer,
		NGPULayers:      int32(*nGPULayers),
		ContextSize:     uint32(*ctxSize),
		VRAMBudgetMB:    uint32(*vramMB),
		CPUThreads:      uint32(*cpuThreads),
		UseCUDA:         *useCUDA,
		DirectIO:        *directIO,
		DeferLoad:       deferLocalLoad,
		Flags:           flags,
	}, tok)
	if err != nil {
		log.Fatalf("Erreur init Passeur: %v", err)
	}
	defer pas.Close()

	sillageArena := sillage.NewArena()
	pas.AttachSillage(sillageArena, sillageArena)
	log.Printf("[Sillage] Arène zéro-copie attachée au Passeur (KVRefiner + MoEStore, alignement 64o)")

	pm := presets.NewManager()
	_ = pm.LoadCustom(filepath.Join(*dataDir, "custom_presets.json"))
	activePreset := pm.Active()
	if flags.EnablePreheat && !flags.MVPMode && !deferLocalLoad {
		promoted, dur, _ := pas.Preheat(activePreset.PinnedExperts, activePreset.ExpertVRAMBudgetMB)
		log.Printf("[Passeur] Préchauffage initial '%s': %d experts promus en %s",
			activePreset.ID, promoted, dur.Round(time.Microsecond))
	}

	modelName := "anubis-hybrid-moe"
	if *modelPath != "" {
		modelName = filepath.Base(*modelPath)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Section 13.1 : Gouvernance thermique automatique + Section 12.5/12.6 boucles d'arrière-plan
	tel.SetThermalCallback(func(s engine.TelemetrySnapshot) {
		throttled := pas.EnforceThermalPolicy(s.GPUTempC, s.CPUTempC)
		if throttled != s.ThermalThrottled {
			tel.Update(func(ts *engine.TelemetrySnapshot) {
				ts.ThermalThrottled = throttled
			})
		}
		if !tel.IsActive() && flags.ExpIdleCalibration {
			if topExp := pas.RunIdleShadowCalibration(); len(topExp) > 0 {
				_, _, _ = pas.Preheat(topExp, activePreset.ExpertVRAMBudgetMB)
			}
		}
		if !tel.IsActive() && flags.ExpDecayingKV {
			_, _ = kvStore.DecayPrecision(pm.Active().ID)
		}
	})
	tel.StartThermalLoop(ctx)

	srv := server.New(comp, tok, kvStore, pas, pm, rec, tel, flags, modelName)
	srv.SetLogHub(logHub)
	srv.SetAgentRunner(agent.NewRunner(agent.Config{
		WorkDir:   *agentDir,
		AllowExec: *agentAllowExec,
		MaxSteps:  8,
	}))
	log.Printf("[Anubis] Serveur prêt sur http://%s (Chat & UI: http://%s/ui | Logs: %s | DLL: %v | CUDA Driver: %v | llama.dll: %v | MVP: %v)",
		*addr, *addr, resolvedLog, pas.UsingNativeDLL(), pas.UsingCUDADriver(), pas.UsingLlamaBackend(), flags.MVPMode)

	if err := srv.ListenAndServe(ctx, *addr); err != nil {
		log.Fatalf("Erreur serveur HTTP: %v", err)
	}
	log.Println("[Anubis] Arrêt propre terminé (quotas OS et flux restaurés).")
}

func runPreheat(args []string) {
	fs := flag.NewFlagSet("preheat", flag.ExitOnError)
	endpoint := fs.String("endpoint", "http://127.0.0.1:8080", "URL du serveur Anubis")
	profile := fs.String("profile", "code_go", "Nom du profil à préchauffer")
	text := fs.String("text", "", "Texte libre (active le mode free_text)")
	vramMB := fs.Uint("vram-budget-mb", 1400, "Budget VRAM cible (Mo)")
	_ = fs.Parse(args)

	mode := "profile"
	if *text != "" {
		mode = "free_text"
	}
	payload := engine.PreheatPayload{
		Mode:         mode,
		Profile:      *profile,
		Text:         *text,
		VRAMBudgetMB: uint32(*vramMB),
	}
	b, _ := json.Marshal(payload)

	resp, err := http.Post(*endpoint+"/v1/experts/preheat", "application/json", bytes.NewReader(b))
	if err != nil {
		log.Fatalf("Erreur connexion %s: %v", *endpoint, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	fmt.Println(string(out))
}

func runReclaim(args []string) {
	fs := flag.NewFlagSet("reclaim", flag.ExitOnError)
	ecoQoS := fs.Bool("eco-qos", true, "Appliquer EcoQoS aux processus cibles")
	capMB := fs.Uint64("cap-ws-mb", 0, "Plafond temporaire Working Set par processus cible (Mo, 0=désactivé)")
	_ = fs.Parse(args)

	cfg := reclaimer.DefaultConfig()
	cfg.EnableEcoQoS = *ecoQoS
	cfg.CapWorkingSetMB = *capMB

	rec := reclaimer.New(cfg)
	rep := rec.Reclaim()
	fmt.Printf("Memory Reclaimer: %s\n  Avant : %.1f Mo dispo\n  Après : %.1f Mo dispo\n  Gain  : %.1f Mo\n  Durée : %s\n",
		rep.Status, rep.BeforeAvailMB, rep.AfterAvailMB, rep.ReclaimedMB, rep.Duration.Round(time.Millisecond))
}

func runBench(args []string) {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	suite := fs.String("suite", "standard", "Suite de bench à exécuter")
	dllPath := fs.String("dll", "", "Chemin vers anubis_core.dll")
	expLookup := fs.Bool("exp-prompt-lookup", false, "Activer Prompt Lookup Decoding pendant le bench")
	_ = fs.Parse(args)

	if *suite != "standard" {
		log.Fatalf("Suite inconnue: %q (seule 'standard' est disponible)", *suite)
	}

	flags := engine.FeatureFlags{ExpPromptLookup: *expLookup}
	tok := balance.NewTokenizer()
	comp := balance.NewCompactor(tok, nil)
	defer comp.Close()

	pas, err := passeur.New(passeur.Config{DLLPath: *dllPath, UseCUDA: true, Flags: flags}, tok)
	if err != nil {
		log.Fatalf("Init Passeur: %v", err)
	}
	defer pas.Close()

	sillageArena := sillage.NewArena()
	pas.AttachSillage(sillageArena, sillageArena)
	log.Printf("[Sillage] Arène zéro-copie attachée au Passeur (KVRefiner + MoEStore, alignement 64o)")

	pm := presets.NewManager()
	res, err := bench.RunStandard(context.Background(), comp, pas, pm)
	if err != nil {
		log.Fatalf("Bench échoué: %v", err)
	}
	fmt.Print(bench.FormatReport(res, flags))
}

func runConvert(args []string) {
	fs := flag.NewFlagSet("convert", flag.ExitOnError)
	inPath := fs.String("in", "", "Fichier .gguf source")
	outPath := fs.String("out", "", "Fichier .anubis destination (aligné 4096o)")
	_ = fs.Parse(args)

	if *inPath == "" || *outPath == "" {
		log.Fatal("Usage: anubis convert --in model.gguf --out model.anubis")
	}
	written, err := passeur.ConvertGGUFToAnubis01(*inPath, *outPath)
	if err != nil {
		log.Fatalf("Conversion échouée: %v", err)
	}
	fmt.Printf("Conversion ANUBIS01 terminée: %s (%d octets, aligné 4096o)\n", *outPath, written)
}

func runWatchdog(args []string) {
	fs := flag.NewFlagSet("watchdog", flag.ExitOnError)
	parentPID := fs.Uint("parent-pid", 0, "PID du processus anubis serve surveillé")
	stateFile := fs.String("state-file", "", "Fichier JSON des PIDs à restaurer")
	_ = fs.Parse(args)
	if *parentPID == 0 || *stateFile == "" {
		os.Exit(1)
	}
	_ = reclaimer.RunWatchdog(uint32(*parentPID), *stateFile)
}
