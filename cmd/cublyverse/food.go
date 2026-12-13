package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/config"
	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
)

// runFood dispatches the food module commands.
func runFood(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("food needs a subcommand: seed, import, source or ingredients")
	}
	switch args[0] {
	case "import":
		return runFoodImport(ctx, args[1:], stdout, stderr)
	case "source":
		return runFoodSource(ctx, args[1:], stdout, stderr)
	case "ingredients":
		return runFoodIngredients(ctx, args[1:], stdout, stderr)
	case "seed":
		return runFoodSeed(ctx, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown food subcommand %q", args[0])
	}
}

// pathList is a repeatable flag; each value is a parquet file or a directory
// holding *.parquet files.
type pathList []string

func (p *pathList) String() string     { return strings.Join(*p, ",") }
func (p *pathList) Set(v string) error { *p = append(*p, v); return nil }

// parquetFiles expands files and directories into a sorted list of files.
func parquetFiles(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			out = append(out, p)
			continue
		}
		found, err := filepath.Glob(filepath.Join(p, "*.parquet"))
		if err != nil || len(found) == 0 {
			return nil, fmt.Errorf("no parquet files in %s", p)
		}
		sort.Strings(found)
		out = append(out, found...)
	}
	return out, nil
}

// runFoodImport dispatches `food import run <source>` and `food import status`.
func runFoodImport(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("food import needs a subcommand: run or status")
	}
	switch args[0] {
	case "run":
		return runFoodImportRun(ctx, args[1:], stdout, stderr)
	case "status":
		return runFoodImportStatus(ctx, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown food import subcommand %q", args[0])
	}
}

// runFoodImportRun loads a dataset into the catalogue. The files are
// downloaded by the owner beforehand; the command does not touch the network.
func runFoodImportRun(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("food import run needs a source: povarenok")
	}
	source := args[0]
	flags := flag.NewFlagSet("food import run "+source, flag.ContinueOnError)
	flags.SetOutput(stderr)
	var files, likes pathList
	flags.Var(&files, "file", "recipe parquet file or directory (d0rj/povarenok_recipes_detail); repeatable")
	flags.Var(&likes, "likes", "likes parquet file or directory (dim/povarenok); repeatable, optional")
	batch := flags.Int("batch", importer.DefaultBatchSize, "normalized recipes written per transaction")
	databaseURL := flags.String("database-url", "", "PostgreSQL URL; defaults to DATABASE_URL")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("food import run takes no positional arguments after the source")
	}
	if source != importer.SourcePovarenok {
		return fmt.Errorf("unknown source %q: only povarenok is imported", source)
	}
	if len(files) == 0 {
		return errors.New("food import run povarenok needs -file")
	}
	recipeFiles, err := parquetFiles(files)
	if err != nil {
		return err
	}
	likeFiles, err := parquetFiles(likes)
	if err != nil {
		return err
	}
	st, _, err := openCatalogStore(ctx, *databaseURL, stderr)
	if err != nil {
		return err
	}
	defer st.Close()
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	runner := &importer.Runner{
		Store: st, Log: logger,
		LockClass: food.LockClassFood, BatchSize: *batch,
	}
	rep, err := runner.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipeFiles, Likes: likeFiles})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s: %d rows in %s\n", rep.Source, rep.Cursor.Total, rep.Elapsed.Round(time.Second))
	fmt.Fprintf(stdout, "  new %d, updated %d, unchanged %d, not imported %d %v\n",
		rep.Stats.Inserted, rep.Stats.Updated, rep.Stats.Unchanged, rep.Stats.Failed, rep.Stats.Unparsed)
	return nil
}

// runFoodImportStatus prints the progress and the totals per source.
func runFoodImportStatus(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("food import status", flag.ContinueOnError)
	flags.SetOutput(stderr)
	databaseURL := flags.String("database-url", "", "PostgreSQL URL; defaults to DATABASE_URL")
	quality := flags.Bool("quality", false, "add the acceptance report of F2-9: all_matched among the 10 thousand best main versions")
	if err := flags.Parse(args); err != nil {
		return err
	}
	st, _, err := openCatalogStore(ctx, *databaseURL, stderr)
	if err != nil {
		return err
	}
	defer st.Close()
	all, err := importer.Status(ctx, st)
	if err != nil {
		return err
	}
	importer.WriteStatus(stdout, all)
	ing, err := importer.ReadIngredientStatus(ctx, st, 30)
	if err != nil {
		return err
	}
	importer.WriteIngredientStatus(stdout, ing)
	dd, err := importer.ReadDedupeStatus(ctx, st.Queries())
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "duplicates: %d groups, %d recipes in them\n", dd.Groups, dd.Recipes)
	if *quality {
		q, err := importer.ReadQualityStatus(ctx, st, 30)
		if err != nil {
			return err
		}
		importer.WriteQualityStatus(stdout, q)
	}
	return nil
}

// runFoodSource switches a source off or on: `food source disable|enable <code>`.
func runFoodSource(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "disable" && args[0] != "enable") {
		return errors.New("food source needs disable or enable and a source code")
	}
	enabled := args[0] == "enable"
	flags := flag.NewFlagSet("food source "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	databaseURL := flags.String("database-url", "", "PostgreSQL URL; defaults to DATABASE_URL")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("food source %s needs one source code", args[0])
	}
	st, _, err := openCatalogStore(ctx, *databaseURL, stderr)
	if err != nil {
		return err
	}
	defer st.Close()
	changed, err := importer.SetSourceEnabled(ctx, st, food.LockClassFood, flags.Arg(0), enabled)
	if err != nil {
		return err
	}
	verb := "hidden"
	if enabled {
		verb = "shown"
	}
	fmt.Fprintf(stdout, "source %s %sd: %d recipes %s, duplicate groups re-elected\n", flags.Arg(0), args[0], changed, verb)
	return nil
}

// runFoodSeed upserts the embedded reference data (sources, aisles, equipment,
// cuisines, ingredients, known dishes). It is safe to run any number of times;
// rows that left the CSV files stay in the database and are only counted.
func runFoodSeed(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("food seed", flag.ContinueOnError)
	flags.SetOutput(stderr)
	databaseURL := flags.String("database-url", "", "PostgreSQL URL; defaults to DATABASE_URL")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("food seed takes no arguments")
	}
	// Validate every file first, dictionaries included, so a bad code fails
	// before anything is written.
	set, err := seed.Load(seed.Data())
	if err != nil {
		return err
	}
	if _, err := seed.LoadDictionaries(seed.Data(), set); err != nil {
		return err
	}
	st, _, err := openCatalogStore(ctx, *databaseURL, stderr)
	if err != nil {
		return err
	}
	defer st.Close()
	rep, err := seed.Run(ctx, st, set)
	if err != nil {
		return err
	}
	rep.Write(stdout)
	return nil
}

// runFoodIngredients lists and approves draft reference ingredients (a draft
// takes no part in nutrition or allergen checks until the owner approves it),
// and resolves the most frequent unknown names through the LLM.
func runFoodIngredients(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "drafts" && args[0] != "approve" && args[0] != "resolve") {
		return fmt.Errorf("food ingredients needs drafts, approve <id> or resolve [--limit N]")
	}
	if args[0] == "resolve" {
		return runFoodIngredientsResolve(ctx, args[1:], stdout, stderr)
	}
	cmd := args[0]
	flags := flag.NewFlagSet("food ingredients "+cmd, flag.ContinueOnError)
	flags.SetOutput(stderr)
	databaseURL := flags.String("database-url", "", "PostgreSQL URL; defaults to DATABASE_URL")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if cmd == "drafts" && flags.NArg() != 0 || cmd == "approve" && flags.NArg() != 1 {
		return fmt.Errorf("usage: food ingredients drafts | food ingredients approve <id> | food ingredients resolve [--limit N]")
	}
	var id uuid.UUID
	if cmd == "approve" {
		var err error
		if id, err = uuid.Parse(flags.Arg(0)); err != nil {
			return fmt.Errorf("ingredient id: %w", err)
		}
	}
	st, _, err := openCatalogStore(ctx, *databaseURL, stderr)
	if err != nil {
		return err
	}
	defer st.Close()
	if cmd == "approve" {
		name, err := st.Queries().FoodApproveIngredient(ctx, pgtype.UUID{Bytes: id, Valid: true})
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("no draft ingredient %s", id)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "approved: %s\n", name)
		// The approved name matches lines it did not before. The catalogue
		// is normalized at import time, so re-run
		// `food import run <source> -file …` to apply the new dictionary:
		// every recipe whose normalized values changed is rewritten in final
		// form.
		fmt.Fprintln(stdout, "re-run the import to apply the new dictionary")
		return nil
	}
	drafts, err := st.Queries().FoodDraftIngredients(ctx)
	if err != nil {
		return err
	}
	if len(drafts) == 0 {
		fmt.Fprintln(stdout, "no draft ingredients")
	}
	for _, d := range drafts {
		fmt.Fprintf(stdout, "%s  %s  (%s)\n", uuid.UUID(d.ID.Bytes), d.Name, strings.Join(d.Synonyms, ", "))
	}
	return nil
}

// runFoodIngredientsResolve asks the LLM about the most frequent unresolved
// ingredient names and stores the validated outcome (F2-10): mappings to
// approved ingredients as synonyms to remember, or new draft ingredients.
// The answer is validated in memory first: anything off schema discards the
// whole pass and writes nothing. The pass shares the daily budget of 200
// names with the background job. The recipes themselves are untouched: a
// repeated `food import run` applies the new synonyms.
func runFoodIngredientsResolve(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("food ingredients resolve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	databaseURL := flags.String("database-url", "", "PostgreSQL URL; defaults to DATABASE_URL")
	limit := flags.Int("limit", importer.MaxResolveNames, "unmatched names to send to the model (at most 200 a day, shared with the background job)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("food ingredients resolve takes no arguments")
	}
	if *limit < 1 {
		return fmt.Errorf("food ingredients resolve needs a positive --limit, got %d", *limit)
	}
	st, _, err := openCatalogStore(ctx, *databaseURL, stderr)
	if err != nil {
		return err
	}
	defer st.Close()
	fcfg, err := config.FoodFromEnv()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	_, _, enrich := agent.FromConfig(fcfg, logger)
	rep, err := (&importer.Resolver{Store: st, Log: logger, LockClass: food.LockClassFood}).Resolve(ctx, enrich, *limit)
	if err != nil {
		return err
	}
	switch {
	case rep.Budgeted:
		fmt.Fprintln(stdout, "daily budget spent: no names sent, try tomorrow")
	case rep.Sent == 0:
		fmt.Fprintln(stdout, "no unresolved ingredient names")
	default:
		fmt.Fprintf(stdout, "sent %d: %d mapped, %d drafts\n", rep.Sent, rep.Mapped, rep.Drafts)
		// The new synonyms match lines the catalogue already holds only
		// when the recipes are normalized again.
		fmt.Fprintln(stdout, "re-run the import to apply the new synonyms")
	}
	return nil
}
