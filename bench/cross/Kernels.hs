{-# LANGUAGE BangPatterns #-}
module Main where

import Data.Array.Unboxed (UArray, (!), listArray)
import Data.Bits
import Data.List (foldl')
import GHC.Float (castDoubleToWord64)
import System.IO

liftValue :: Int -> Int
liftValue i = (3 * i + 7) .&. 0x7fffffff

sumTo, mix :: Int -> Int -> Int
sumTo 0 !x = x
sumTo n !x = sumTo (n - 1) (x + n)
mix 0 !x = x
mix n !x = mix (n - 1) (((x `xor` (x `shiftR` 13)) * 1664525 + 1013904223) .&. 0x7fffffff)

damp :: Int -> Double -> Double
damp 0 !x = x
damp n !x = damp (n - 1) ((x + fromIntegral (n .&. 255)) * 0.9999997)

visit :: Int -> Int -> Int
visit n seed = go n 0
  where
    xs :: UArray Int Int
    xs = listArray (0, n-1) (map liftValue [seed .. seed+n-1])
    go 0 !a = a
    go i !a = go (i-1) (((a + xs ! ((i*17) .&. (n-1))) `xor` i) .&. 0x7fffffff)

run :: Int -> Int -> Int -> Int
run 0 _ seed = seed
run 1 n seed = sumTo n seed
run 2 n seed = mix n seed
run 3 n seed = foldl' (+) 0 (filter (\x -> x .&. 7 < 3) (map liftValue [seed .. seed+n-1]))
run 4 n seed = fromIntegral (castDoubleToWord64 (damp n (fromIntegral seed)))
run 5 n seed = visit n seed
run 6 n seed = sum [foldl' (+) 0 (take n (iterate (+1) s)) | s <- [seed .. seed+15]]
run _ _ _ = error "bad job"

main :: IO ()
main = do
  hSetBuffering stdout LineBuffering
  getContents >>= putStr . unlines . map solve . lines
  where
    solve line = case map read (words line) of
      [job,n,seed] -> show (run job n seed)
      _ -> error "bad input"
