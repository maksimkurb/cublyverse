// Package importer reads recipe sources for the food module.
//
// This file reads the povarenok datasets from Hugging Face
// (d0rj/povarenok_recipes_detail for recipes, dim/povarenok for likes).
package importer

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/parquet-go/parquet-go"
)

// Ingredient is one ingredient line of a povarenok recipe: a name and a
// free-text amount ("2 шт.", "по вкусу").
type Ingredient struct {
	Count *string `parquet:"count,optional" json:"count"`
	Name  *string `parquet:"name,optional" json:"name"`
}

// Nutrition is calories and macros of a dish ("100 г блюда" or per portion).
type Nutrition struct {
	Carb    *float64 `parquet:"carb,optional" json:"carb"`
	Fats    *float64 `parquet:"fats,optional" json:"fats"`
	Kcal    *float64 `parquet:"kcal,optional" json:"kcal"`
	Protein *float64 `parquet:"protein,optional" json:"protein"`
}

// NAEValue groups the nutrition blocks the dataset has.
type NAEValue struct {
	Per100g    *Nutrition `parquet:"100 г блюда,optional" json:"per_100g"`
	WholeDish  *Nutrition `parquet:"Готового блюда,optional" json:"whole_dish"`
	PerPortion *Nutrition `parquet:"Порции,optional" json:"per_portion"`
}

// PovarenokRecipe is a row of d0rj/povarenok_recipes_detail. The likes come
// from dim/povarenok and are joined by URL (ReadLikes).
type PovarenokRecipe struct {
	Title                       *string      `parquet:"title,optional" json:"title"`
	PageURL                     *string      `parquet:"page_url,optional" json:"page_url"`
	MainImageURL                *string      `parquet:"main_image_url,optional" json:"main_image_url"`
	Description                 *string      `parquet:"description,optional" json:"description"`
	CreationDatetime            *string      `parquet:"creation_datetime,optional" json:"creation_datetime"`
	Views                       *int64       `parquet:"views,optional" json:"views"`
	Kroshki                     []string     `parquet:"kroshki,list,optional" json:"kroshki"`
	Ingredients                 []Ingredient `parquet:"ingredients,list,optional" json:"ingredients"`
	CookingTime                 *string      `parquet:"cooking_time,optional" json:"cooking_time"`
	PortionsCount               *string      `parquet:"portions_count,optional" json:"portions_count"`
	CookingSteps                []string     `parquet:"cooking_steps,list,optional" json:"cooking_steps"`
	CookingStepsImagesURLs      []string     `parquet:"cooking_steps_images_urls,list,optional" json:"cooking_steps_images_urls"`
	CookingAdditionalImagesURLs []string     `parquet:"cooking_additional_images_urls,list,optional" json:"cooking_additional_images_urls"`
	Purposes                    []string     `parquet:"purposes,list,optional" json:"purposes"`
	Tags                        []string     `parquet:"tags,list,optional" json:"tags"`
	Tastes                      []string     `parquet:"tastes,list,optional" json:"tastes"`
	NAEValue                    *NAEValue    `parquet:"nae_value,optional" json:"nae_value"`
	UserPhotosURLs              []string     `parquet:"user_photos_urls,list,optional" json:"user_photos_urls"`
	RecipeVariantsURLs          []string     `parquet:"recipe_variants_urls,list,optional" json:"recipe_variants_urls"`
}

// likeRow is the part of a dim/povarenok row we need.
type likeRow struct {
	Link  *string `parquet:"link,optional"`
	Likes *int64  `parquet:"likes,optional"`
}

// ForEachRow streams the rows of the parquet files, in the order of paths, into
// fn, starting at the global row number from (0-based, counted over all files
// together). fn gets the global row number of each row; an error from fn stops
// the read and is returned as is. Files before from are skipped without being
// read.
func ForEachRow[T any](paths []string, from int64, fn func(row int64, r T) error) error {
	var base int64
	for _, p := range paths {
		n, err := forEachFileRow(p, base, from, fn)
		if err != nil {
			return err
		}
		base += n
	}
	return nil
}

// CountRows returns the number of rows of every parquet file, from the file
// footers only.
func CountRows(paths []string) ([]int64, error) {
	out := make([]int64, len(paths))
	for i, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		st, err := f.Stat()
		if err == nil {
			var pf *parquet.File
			if pf, err = parquet.OpenFile(f, st.Size()); err == nil {
				out[i] = pf.NumRows()
			}
		}
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", p, err)
		}
	}
	return out, nil
}

// forEachFileRow reads one file whose first row has the global number base and
// returns its row count.
func forEachFileRow[T any](path string, base, from int64, fn func(row int64, r T) error) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	pf, err := parquet.OpenFile(f, st.Size())
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", path, err)
	}
	total := pf.NumRows()
	if base+total <= from {
		return total, nil
	}
	r := parquet.NewGenericReader[T](pf)
	defer r.Close()
	if skip := from - base; skip > 0 {
		if err := r.SeekToRow(skip); err != nil {
			return 0, fmt.Errorf("seek %s to row %d: %w", path, skip, err)
		}
	}
	row := max(base, from)
	buf := make([]T, 256)
	for {
		n, err := r.Read(buf)
		for i := 0; i < n; i++ {
			if ferr := fn(row, buf[i]); ferr != nil {
				return 0, ferr
			}
			row++
		}
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return 0, fmt.Errorf("read %s: %w", path, err)
		}
	}
}

// ReadLikes reads dim/povarenok files into a map URL -> likes. The dataset has
// repeated URLs; the largest value wins.
func ReadLikes(paths ...string) (map[string]int64, error) {
	likes := map[string]int64{}
	for _, p := range paths {
		_, err := forEachFileRow(p, 0, 0, func(_ int64, r likeRow) error {
			if r.Link == nil || r.Likes == nil {
				return nil
			}
			if cur, ok := likes[*r.Link]; !ok || *r.Likes > cur {
				likes[*r.Link] = *r.Likes
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return likes, nil
}
