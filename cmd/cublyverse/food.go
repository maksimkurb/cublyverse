package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
)

// runFood dispatches the food module commands.
func runFood(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("food needs a subcommand: sample or seed")
	}
	switch args[0] {
	case "sample":
		return runFoodSample(ctx, args[1:], stdout, stderr)
	case "seed":
		return runFoodSeed(ctx, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown food subcommand %q", args[0])
	}
}

// runFoodSample is the temporary F0-2 command: the most liked povarenok
// recipes as JSON.
func runFoodSample(_ context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("food sample", flag.ContinueOnError)
	flags.SetOutput(stderr)
	recipes := flags.String("recipes", "", "directory with d0rj/povarenok_recipes_detail *.parquet files")
	likes := flags.String("likes", "", "directory with dim/povarenok *.parquet files")
	n := flags.Int("n", 1000, "number of recipes to keep")
	out := flags.String("out", "", "output JSON file (default: stdout)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *recipes == "" || *likes == "" {
		return fmt.Errorf("food sample needs -recipes and -likes")
	}
	recipeFiles, err := filepath.Glob(filepath.Join(*recipes, "*.parquet"))
	if err != nil || len(recipeFiles) == 0 {
		return fmt.Errorf("no parquet files in %s", *recipes)
	}
	likeFiles, err := filepath.Glob(filepath.Join(*likes, "*.parquet"))
	if err != nil || len(likeFiles) == 0 {
		return fmt.Errorf("no parquet files in %s", *likes)
	}
	lk, err := importer.ReadLikes(likeFiles...)
	if err != nil {
		return err
	}
	top, err := importer.TopByLikes(recipeFiles, lk, *n)
	if err != nil {
		return err
	}
	w := stdout
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", " ")
	if err := enc.Encode(top); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "recipes with likes: %d, written: %d\n", len(lk), len(top))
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
