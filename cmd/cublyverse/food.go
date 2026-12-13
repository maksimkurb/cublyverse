package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
)

// runFood dispatches the food module commands.
func runFood(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("food needs a subcommand: sample")
	}
	switch args[0] {
	case "sample":
		return runFoodSample(ctx, args[1:], stdout, stderr)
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
